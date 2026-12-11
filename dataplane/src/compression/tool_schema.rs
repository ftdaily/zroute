//! Tool-schema compression engine.
//!
//! Strips annotation keys (`x-*`, `examples`, `$comment`, `title`) from
//! tool/function schemas and truncates over-long `description` strings to
//! 120 characters. Only the top-level `tools` and `functions` arrays are
//! modified; everything else (including `messages`) is left untouched.

use serde_json::{Map, Value};

use super::CompressionEngine;
use crate::pb::CompressionMode;

/// Maximum retained length (in Unicode scalar values) of a schema
/// `description` string.
const MAX_DESCRIPTION_CHARS: usize = 120;

/// Returns `true` for annotation keys that carry no schema semantics and
/// are safe to strip from a schema object.
fn is_annotation_key(key: &str) -> bool {
    key.starts_with("x-") || matches!(key, "$comment" | "examples" | "title")
}

/// Recursively cleans a schema object in place.
///
/// Annotation keys are removed from `map` itself, its `description` is
/// truncated, and every nested object/array value is cleaned. The sole
/// exception is a `properties` object: its keys are user-supplied
/// parameter names (which may legitimately be `title` or `x-foo`), so only
/// each property's schema value is cleaned, never the names themselves.
fn clean_schema_object(map: &mut Map<String, Value>) {
    map.retain(|key, _value| !is_annotation_key(key));

    if let Some(Value::String(description)) = map.get_mut("description")
        && description.chars().count() > MAX_DESCRIPTION_CHARS
    {
        *description = description.chars().take(MAX_DESCRIPTION_CHARS).collect();
    }

    for (key, value) in map.iter_mut() {
        match (key.as_str(), value) {
            ("properties", Value::Object(properties)) => {
                for property_schema in properties.values_mut() {
                    clean_value(property_schema);
                }
            }
            // Covers the `items` key (object form), nested schema objects,
            // and arrays (including nested arrays) via generic recursion.
            (_, value) => clean_value(value),
        }
    }
}

/// Cleans every schema object reachable from `value`, descending through
/// nested arrays.
fn clean_value(value: &mut Value) {
    match value {
        Value::Object(map) => clean_schema_object(map),
        Value::Array(items) => {
            for item in items.iter_mut() {
                clean_value(item);
            }
        }
        _ => {}
    }
}

/// Cleans one element of a top-level `tools`/`functions` array.
///
/// OpenAI-style elements carry the definition under `function`; legacy
/// elements are function definitions themselves. When an element has both
/// a `function` object and looks like a function definition itself (has
/// `name` and/or `parameters`), both are cleaned: cleaning the element
/// recurses into its `function` value, so cleaning `function` first and
/// then the element is idempotent.
fn clean_tool_element(element: &mut Value) {
    let Value::Object(map) = element else {
        return;
    };

    let looks_like_function = map.contains_key("name") || map.contains_key("parameters");

    if let Some(Value::Object(function_map)) = map.get_mut("function") {
        clean_schema_object(function_map);
    }
    if looks_like_function {
        clean_schema_object(map);
    }
}

/// Compression engine that shrinks tool/function schemas by stripping
/// annotation keys and truncating long descriptions.
#[derive(Debug, Default, Clone, Copy)]
pub struct ToolSchemaEngine;

impl ToolSchemaEngine {
    pub fn new() -> Self {
        Self
    }
}

impl CompressionEngine for ToolSchemaEngine {
    /// `mode` and `preset` are intentionally ignored: annotation stripping
    /// and description truncation are deterministic and do not depend on
    /// compression intensity or preset selection.
    ///
    /// Malformed JSON and non-object roots are returned unchanged rather
    /// than treated as an error, so callers can always fall back to the
    /// original body.
    fn compress(
        &self,
        body: &[u8],
        _mode: CompressionMode,
        _preset: &str,
    ) -> Result<Vec<u8>, String> {
        let mut root: Value = match serde_json::from_slice(body) {
            Ok(value) => value,
            Err(_) => return Ok(body.to_vec()),
        };

        let Some(root_map) = root.as_object_mut() else {
            return Ok(body.to_vec());
        };

        for key in ["tools", "functions"] {
            if let Some(Value::Array(elements)) = root_map.get_mut(key) {
                for element in elements.iter_mut() {
                    clean_tool_element(element);
                }
            }
        }

        serde_json::to_string(&root)
            .map(String::into_bytes)
            .map_err(|error| error.to_string())
    }
}

#[cfg(test)]
mod tests {
    use serde_json::json;

    use super::*;

    fn compress_json(body: &Value) -> Value {
        let bytes = serde_json::to_vec(body).expect("fixture must serialize");
        let output = ToolSchemaEngine::new()
            .compress(&bytes, CompressionMode::Lite, "")
            .expect("engine must not return Err for valid JSON");
        serde_json::from_slice(&output).expect("engine output must be valid JSON")
    }

    fn compress_bytes(body: &[u8]) -> Vec<u8> {
        ToolSchemaEngine
            .compress(body, CompressionMode::Lite, "")
            .expect("engine must not return Err")
    }

    fn assert_annotations_absent(object: &Value) {
        let map = object.as_object().expect("expected a JSON object");
        for key in ["$comment", "examples", "title"] {
            assert!(!map.contains_key(key), "annotation key {key} must be removed");
        }
        assert!(
            map.keys().all(|key| !key.starts_with("x-")),
            "x-* annotation keys must be removed"
        );
    }

    fn description_of(object: &Value) -> &str {
        object["description"]
            .as_str()
            .expect("description must be a string")
    }

    #[test]
    fn openai_style_tool_function_is_cleaned() {
        let long_function_description = "d".repeat(200);
        let long_property_description = "d".repeat(200);
        let input = json!({
            "tools": [{
                "type": "function",
                "function": {
                    "name": "get_weather",
                    "title": "Weather",
                    "examples": [{ "city": "Paris" }],
                    "$comment": "internal note",
                    "x-vendor": { "tier": 1 },
                    "description": long_function_description,
                    "parameters": {
                        "type": "object",
                        "title": "Params",
                        "x-internal": true,
                        "required": ["city"],
                        "properties": {
                            "city": {
                                "type": "string",
                                "title": "City",
                                "examples": ["Paris"],
                                "$comment": "internal",
                                "x-flag": true,
                                "description": long_property_description
                            }
                        }
                    }
                }
            }]
        });

        let output = compress_json(&input);
        let function = &output["tools"][0]["function"];
        let parameters = &function["parameters"];
        let property = &parameters["properties"]["city"];

        assert_eq!(output["tools"][0]["type"], "function");
        assert_annotations_absent(function);
        assert_annotations_absent(parameters);
        assert_annotations_absent(property);

        assert_eq!(description_of(function), "d".repeat(120).as_str());
        assert_eq!(description_of(property), "d".repeat(120).as_str());

        assert_eq!(function["name"], "get_weather");
        assert_eq!(parameters["type"], "object");
        assert_eq!(parameters["required"], json!(["city"]));

        let properties = parameters["properties"]
            .as_object()
            .expect("properties must be an object");
        assert_eq!(properties.len(), 1);
        assert!(properties.contains_key("city"));
        assert_eq!(property["type"], "string");
    }

    #[test]
    fn property_named_title_or_x_custom_survives() {
        let input = json!({
            "tools": [{
                "type": "function",
                "function": {
                    "name": "f",
                    "parameters": {
                        "type": "object",
                        "properties": {
                            "title": { "type": "string", "description": "short" },
                            "x-custom": { "type": "integer", "description": "custom prop" },
                            "plain": { "type": "boolean" }
                        }
                    }
                }
            }]
        });

        let output = compress_json(&input);
        let properties = &output["tools"][0]["function"]["parameters"]["properties"];

        assert_eq!(properties["title"]["type"], "string");
        assert_eq!(properties["title"]["description"], "short");
        assert_eq!(properties["x-custom"]["type"], "integer");
        assert_eq!(properties["x-custom"]["description"], "custom prop");
        assert_eq!(properties["plain"]["type"], "boolean");
    }

    #[test]
    fn legacy_functions_array_element_is_cleaned_as_function_definition() {
        let long_description = "y".repeat(150);
        let input = json!({
            "functions": [{
                "name": "legacy_fn",
                "title": "Legacy",
                "examples": [{}],
                "x-legacy": true,
                "description": long_description,
                "parameters": {
                    "type": "object",
                    "$comment": "internal",
                    "x-internal": 1,
                    "properties": {
                        "q": { "type": "string", "title": "Q" }
                    }
                }
            }]
        });

        let output = compress_json(&input);
        let function = &output["functions"][0];
        let parameters = &function["parameters"];

        assert_annotations_absent(function);
        assert_annotations_absent(parameters);
        assert_annotations_absent(&parameters["properties"]["q"]);
        assert_eq!(description_of(function), "y".repeat(120).as_str());
        assert_eq!(function["name"], "legacy_fn");
        assert_eq!(parameters["type"], "object");
        let properties = parameters["properties"]
            .as_object()
            .expect("properties object");
        assert!(properties.contains_key("q"));
    }

    #[test]
    fn messages_are_left_untouched() {
        let long_text = "z".repeat(300);
        let input = json!({
            "messages": [
                { "role": "user", "content": "x-foo title examples $comment" },
                { "role": "assistant", "content": long_text }
            ],
            "tools": [{
                "type": "function",
                "function": {
                    "name": "f",
                    "title": "T",
                    "x-vendor": true,
                    "parameters": { "type": "object", "properties": {} }
                }
            }]
        });

        let output = compress_json(&input);

        assert_eq!(output["messages"], input["messages"]);
        assert_annotations_absent(&output["tools"][0]["function"]);
    }

    #[test]
    fn description_at_limit_is_unchanged_and_over_limit_is_truncated() {
        let exact_description = "a".repeat(120);
        let over_description = "b".repeat(121);
        let input = json!({
            "tools": [
                {
                    "type": "function",
                    "function": {
                        "name": "exact",
                        "description": exact_description,
                        "parameters": { "type": "object" }
                    }
                },
                {
                    "type": "function",
                    "function": {
                        "name": "over",
                        "description": over_description,
                        "parameters": { "type": "object" }
                    }
                }
            ]
        });

        let output = compress_json(&input);
        let exact = description_of(&output["tools"][0]["function"]);
        let over = description_of(&output["tools"][1]["function"]);

        assert_eq!(exact, "a".repeat(120).as_str());
        assert_eq!(exact.chars().count(), 120);
        assert_eq!(over, "b".repeat(120).as_str());
        assert_eq!(over.chars().count(), 120);
    }

    #[test]
    fn non_json_and_non_object_bodies_pass_through_and_unrelated_json_is_unchanged() {
        assert_eq!(compress_bytes(b"not json {").as_slice(), b"not json {".as_slice());
        assert_eq!(compress_bytes(b"[1, 2, 3]").as_slice(), b"[1, 2, 3]".as_slice());

        let input = json!({
            "model": "some-model",
            "temperature": 0.5,
            "messages": [{ "role": "user", "content": "hi" }]
        });
        let output = compress_json(&input);
        assert_eq!(output, input);
    }

    #[test]
    fn nested_items_schema_is_cleaned_and_type_preserved() {
        let long_description = "i".repeat(200);
        let input = json!({
            "tools": [
                {
                    "type": "function",
                    "function": {
                        "name": "with_object_items",
                        "parameters": {
                            "type": "object",
                            "items": {
                                "type": "string",
                                "title": "Item",
                                "examples": ["a"],
                                "x-internal": true,
                                "description": long_description
                            }
                        }
                    }
                },
                {
                    "type": "function",
                    "function": {
                        "name": "with_tuple_items",
                        "parameters": {
                            "type": "object",
                            "items": [
                                { "type": "string", "x-a": 1, "title": "T" },
                                { "type": "integer", "$comment": "c" }
                            ]
                        }
                    }
                }
            ]
        });

        let output = compress_json(&input);
        let object_items = &output["tools"][0]["function"]["parameters"]["items"];
        assert_annotations_absent(object_items);
        assert_eq!(object_items["type"], "string");
        assert_eq!(description_of(object_items), "i".repeat(120).as_str());

        let tuple_items = &output["tools"][1]["function"]["parameters"]["items"];
        assert_annotations_absent(&tuple_items[0]);
        assert_annotations_absent(&tuple_items[1]);
        assert_eq!(tuple_items[0]["type"], "string");
        assert_eq!(tuple_items[1]["type"], "integer");
    }
}
