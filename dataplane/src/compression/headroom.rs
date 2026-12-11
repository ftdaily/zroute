//! Headroom structural compaction for `tool`/`user` message contents.
//!
//! The transform finds a JSON array of flat, homogeneous objects (at least
//! 8 rows) inside an eligible message content string and rewrites it as a
//! compact header-plus-rows block:
//!
//! ```text
//! [8]{id,name}:
//!   1,item-1
//!   2,item-2
//! ```
//!
//! Eligibility and safety gates are deliberately narrow:
//!
//! - Only `root["messages"]` elements with role `tool` or `user` are
//!   touched, and only when the message has no `tool_calls` key (tool-call
//!   arguments stay protected). Top-level `tools`/`functions` are never
//!   modified.
//! - Only string contents and `{"type":"text"}` content-array parts are
//!   considered.
//! - Compaction only applies when every row is an object with the same key
//!   set, every cell is a scalar (string/number/bool/null), no string cell
//!   contains `,`, `\n`, or `\r` or has leading/trailing whitespace, and
//!   the compacted block is strictly shorter than the matched span.
//! - Anything else, including non-JSON bodies and non-object roots, is
//!   returned unchanged.

// The trait itself lives in the parent `compression` module.
use super::CompressionEngine;
use crate::pb::CompressionMode;
use serde_json::Value;

/// Minimum number of array rows required before compaction is attempted.
const MIN_ROWS: usize = 8;

/// Upper bound on embedded-array parse attempts per text.
///
/// The start/end bracket search is quadratic in the number of brackets and
/// each attempt parses a candidate span, so attempts are capped to keep a
/// pathological text from turning into unbounded work. Real tool payloads
/// (and the test inputs) are far below this bound.
const MAX_EMBEDDED_PARSE_ATTEMPTS: usize = 2048;

/// Lossless structural compaction engine (see module docs).
#[derive(Debug, Default)]
pub struct HeadroomEngine;

impl HeadroomEngine {
    pub fn new() -> Self {
        Self
    }
}

impl CompressionEngine for HeadroomEngine {
    /// Compact JSON object arrays inside eligible message contents.
    ///
    /// `mode` and `preset` are intentionally ignored: whether compression
    /// runs at all (mode `Off`, passthrough strategy, target ratios, and
    /// the inflation guard) is registry/policy work handled by the parent
    /// `compression` module before an engine is invoked. This engine's
    /// transform is a single fixed, lossless structural rewrite with its
    /// own strict gates, so there is no per-mode or per-preset variation
    /// to apply; `preset` is reserved for future tuning and is inert today.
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
        if !root.is_object() {
            return Ok(body.to_vec());
        }

        if let Some(Value::Array(messages)) = root.get_mut("messages") {
            for message in messages {
                let Some(object) = message.as_object_mut() else {
                    continue;
                };
                // Messages carrying tool calls keep their arguments intact.
                if object.contains_key("tool_calls") {
                    continue;
                }
                let eligible_role = matches!(
                    object.get("role").and_then(Value::as_str),
                    Some("tool" | "user")
                );
                if !eligible_role {
                    continue;
                }

                match object.get_mut("content") {
                    Some(Value::String(text)) => {
                        if let Some(compacted) = compact_text(text) {
                            *text = compacted;
                        }
                    }
                    Some(Value::Array(parts)) => {
                        for part in parts {
                            let Some(part_object) = part.as_object_mut() else {
                                continue;
                            };
                            if part_object.get("type").and_then(Value::as_str) != Some("text") {
                                continue;
                            }
                            if let Some(Value::String(text)) = part_object.get_mut("text")
                                && let Some(compacted) = compact_text(text)
                            {
                                *text = compacted;
                            }
                        }
                    }
                    _ => {}
                }
            }
        }

        match serde_json::to_string(&root) {
            Ok(serialized) => Ok(serialized.into_bytes()),
            Err(_) => Ok(body.to_vec()),
        }
    }
}

/// Try to compact a JSON object array inside `text`.
///
/// Returns the rewritten text when a span was compacted, or `None` when
/// the text must be left unchanged.
fn compact_text(text: &str) -> Option<String> {
    // Whole-text array: the span is the entire text. If it parses as an
    // array but does not compact, the text is left unchanged rather than
    // hunting for nested spans inside a JSON document.
    if let Ok(Value::Array(rows)) = serde_json::from_str::<Value>(text) {
        return compact_array(&rows, text.chars().count());
    }

    // Embedded array search: for each '[' from left to right, try each ']'
    // from the last one backwards. The first span that parses as an array
    // and compacts successfully wins; surrounding text is preserved.
    let bytes = text.as_bytes();
    let starts: Vec<usize> = bytes
        .iter()
        .enumerate()
        .filter_map(|(index, byte)| (*byte == b'[').then_some(index))
        .collect();
    let ends: Vec<usize> = bytes
        .iter()
        .enumerate()
        .filter_map(|(index, byte)| (*byte == b']').then_some(index))
        .collect();

    let mut attempts = 0usize;
    for &start in &starts {
        for &end in ends.iter().rev() {
            if end < start {
                break;
            }
            attempts += 1;
            if attempts > MAX_EMBEDDED_PARSE_ATTEMPTS {
                return None;
            }
            let Some(span) = text.get(start..=end) else {
                continue;
            };
            if let Ok(Value::Array(rows)) = serde_json::from_str::<Value>(span)
                && let Some(compacted) = compact_array(&rows, span.chars().count())
            {
                let mut replaced = String::with_capacity(text.len());
                replaced.push_str(text.get(..start)?);
                replaced.push_str(&compacted);
                replaced.push_str(text.get(end + 1..)?);
                return Some(replaced);
            }
        }
    }
    None
}

/// Render a parsed array as `[n]{col,col}:` plus one `  cell,cell` line
/// per row, or return `None` when any compaction gate fails.
///
/// `span_chars` is the character count of the span the array was parsed
/// from; the compacted form must be strictly shorter to win.
fn compact_array(rows: &[Value], span_chars: usize) -> Option<String> {
    if rows.len() < MIN_ROWS {
        return None;
    }
    let first = rows.first()?.as_object()?;
    // serde_json's default Map iterates keys in sorted order; sort
    // explicitly so the header stays sorted even if the `preserve_order`
    // feature is enabled by another crate in the build.
    let mut columns: Vec<String> = first.keys().cloned().collect();
    columns.sort();

    let mut compacted = format!("[{}]{{{}}}:", rows.len(), columns.join(","));
    for row in rows {
        let object = row.as_object()?;
        if object.len() != columns.len()
            || !columns.iter().all(|column| object.contains_key(column.as_str()))
        {
            return None;
        }
        let mut cells = Vec::with_capacity(columns.len());
        for column in &columns {
            let cell = object.get(column.as_str())?;
            cells.push(render_cell(cell)?);
        }
        compacted.push_str("\n  ");
        compacted.push_str(&cells.join(","));
    }

    if compacted.chars().count() >= span_chars {
        return None;
    }
    Some(compacted)
}

/// Render one scalar cell for the compacted block.
///
/// Returns `None` for nested objects/arrays and for strings that would
/// make the comma/newline-separated format ambiguous or lossy: strings
/// containing `,`, `\n`, or `\r`, or with leading/trailing whitespace.
fn render_cell(cell: &Value) -> Option<String> {
    match cell {
        Value::String(text) => {
            let has_forbidden_char = text.chars().any(|ch| matches!(ch, ',' | '\n' | '\r'));
            if has_forbidden_char || text.trim() != text.as_str() {
                return None;
            }
            Some(text.clone())
        }
        Value::Number(_) => serde_json::to_string(cell).ok(),
        Value::Bool(flag) => Some(flag.to_string()),
        Value::Null => Some("null".to_string()),
        Value::Array(_) | Value::Object(_) => None,
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use serde_json::json;

    fn rows(n: usize) -> Vec<Value> {
        (1..=n)
            .map(|i| json!({"id": i, "name": format!("item-{i}")}))
            .collect()
    }

    fn array_text(n: usize) -> String {
        serde_json::to_string(&Value::Array(rows(n))).expect("rows must serialize")
    }

    fn body_with(role: &str, content: Value) -> Vec<u8> {
        serde_json::to_vec(&json!({
            "messages": [{"role": role, "content": content}]
        }))
        .expect("test body must serialize")
    }

    fn run(body: &[u8]) -> Vec<u8> {
        HeadroomEngine::new()
            .compress(body, CompressionMode::Standard, "")
            .expect("engine must not error on test input")
    }

    fn content_string(out: &[u8], index: usize) -> String {
        let root: Value = serde_json::from_slice(out).expect("output must be JSON");
        root["messages"][index]["content"]
            .as_str()
            .expect("content must be a string")
            .to_string()
    }

    #[test]
    fn tool_message_array_content_is_compacted() {
        let out = run(&body_with("tool", Value::String(array_text(8))));
        let content = content_string(&out, 0);

        assert!(content.starts_with("[8]{id,name}:"), "got: {content}");
        let lines: Vec<&str> = content.lines().collect();
        assert_eq!(lines.len(), 9, "header plus 8 data lines: {content}");
        assert_eq!(lines[1], "  1,item-1");
        assert!(!content.contains("\"id\""), "got: {content}");
    }

    #[test]
    fn user_message_embedded_array_is_compacted_preserving_surroundings() {
        let text = format!("Result:\n{}\nDone", array_text(8));
        let out = run(&body_with("user", Value::String(text)));
        let content = content_string(&out, 0);

        assert!(content.starts_with("Result:\n"), "got: {content}");
        assert!(content.ends_with("\nDone"), "got: {content}");
        assert!(content.contains("[8]{id,name}:"), "got: {content}");
    }

    #[test]
    fn seven_rows_are_left_unchanged() {
        let expected = array_text(7);
        let out = run(&body_with("tool", Value::String(expected.clone())));
        assert_eq!(content_string(&out, 0), expected);
    }

    #[test]
    fn heterogeneous_rows_are_left_unchanged() {
        let mut hetero_rows = rows(8);
        hetero_rows[2]
            .as_object_mut()
            .expect("row must be an object")
            .insert("extra".to_string(), json!(1));
        let expected =
            serde_json::to_string(&Value::Array(hetero_rows)).expect("rows must serialize");

        let out = run(&body_with("tool", Value::String(expected.clone())));
        assert_eq!(content_string(&out, 0), expected);
    }

    #[test]
    fn nested_cell_values_are_left_unchanged() {
        let nested: Vec<Value> = (1..=8)
            .map(|i| json!({"id": i, "meta": {"x": 1}}))
            .collect();
        let expected =
            serde_json::to_string(&Value::Array(nested)).expect("rows must serialize");

        let out = run(&body_with("tool", Value::String(expected.clone())));
        assert_eq!(content_string(&out, 0), expected);
    }

    #[test]
    fn string_cell_containing_a_comma_is_left_unchanged() {
        let mut comma_rows = rows(8);
        comma_rows[0]
            .as_object_mut()
            .expect("row must be an object")
            .insert("name".to_string(), json!("item,1"));
        let expected =
            serde_json::to_string(&Value::Array(comma_rows)).expect("rows must serialize");

        let out = run(&body_with("tool", Value::String(expected.clone())));
        assert_eq!(content_string(&out, 0), expected);
    }

    #[test]
    fn system_and_assistant_messages_are_left_unchanged() {
        let body = serde_json::to_vec(&json!({
            "messages": [
                {"role": "system", "content": array_text(8)},
                {"role": "assistant", "content": array_text(8)}
            ]
        }))
        .expect("test body must serialize");

        let out = run(&body);
        assert_eq!(content_string(&out, 0), array_text(8));
        assert_eq!(content_string(&out, 1), array_text(8));
    }

    #[test]
    fn top_level_tools_are_left_unchanged() {
        let body = serde_json::to_vec(&json!({
            "messages": [{"role": "tool", "content": array_text(8)}],
            "tools": rows(8)
        }))
        .expect("test body must serialize");

        let out = run(&body);
        assert!(
            content_string(&out, 0).starts_with("[8]{id,name}:"),
            "message should still compact"
        );
        let root: Value = serde_json::from_slice(&out).expect("output must be JSON");
        assert_eq!(root["tools"], json!(rows(8)));
    }

    #[test]
    fn message_with_tool_calls_is_left_unchanged() {
        let body = serde_json::to_vec(&json!({
            "messages": [{
                "role": "user",
                "content": array_text(8),
                "tool_calls": [{"id": "call_1", "type": "function"}]
            }]
        }))
        .expect("test body must serialize");

        let out = run(&body);
        assert_eq!(content_string(&out, 0), array_text(8));
    }

    #[test]
    fn non_json_body_and_non_object_rows_are_left_unchanged() {
        let body = b"not json {".to_vec();
        assert_eq!(run(&body), body);

        let root_array = b"[1,2,3]".to_vec();
        assert_eq!(run(&root_array), root_array);

        let expected = serde_json::to_string(&json!([1, 2, 3, 4, 5, 6, 7, 8]))
            .expect("value must serialize");
        let out = run(&body_with("tool", Value::String(expected.clone())));
        assert_eq!(content_string(&out, 0), expected);
    }

    #[test]
    fn content_array_text_part_is_compacted() {
        let content = json!([{"type": "text", "text": array_text(8)}]);
        let out = run(&body_with("tool", content));

        let root: Value = serde_json::from_slice(&out).expect("output must be JSON");
        let text = root["messages"][0]["content"][0]["text"]
            .as_str()
            .expect("text part must be a string");
        assert!(text.starts_with("[8]{id,name}:"), "got: {text}");
        assert!(!text.contains("\"id\""), "got: {text}");
    }
}
