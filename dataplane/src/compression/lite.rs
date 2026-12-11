//! Lite compression: whitespace cleanup and consecutive-duplicate-line
//! removal for eligible messages in an OpenAI-style chat request body.

use serde_json::Value;

use super::CompressionEngine;
use crate::pb::CompressionMode;

/// Lite engine: cleans message content text in place.
///
/// Only the `content` of eligible `messages` entries is touched. Every
/// other value (top-level keys, tool definitions, protected messages) is
/// reserialized unchanged.
#[derive(Debug, Clone, Copy, Default)]
pub struct LiteEngine;

impl LiteEngine {
    pub fn new() -> Self {
        Self
    }
}

impl CompressionEngine for LiteEngine {
    fn compress(
        &self,
        body: &[u8],
        _mode: CompressionMode,
        _preset: &str,
    ) -> Result<Vec<u8>, String> {
        // `mode` and `preset` are intentionally ignored: every non-Off mode
        // that reaches this engine runs the same default behaviour (the
        // registry skips Off before dispatch).
        let Ok(mut root) = serde_json::from_slice::<Value>(body) else {
            return Ok(body.to_vec());
        };
        if !root.is_object() {
            return Ok(body.to_vec());
        }
        if let Some(messages) = root.get_mut("messages").and_then(Value::as_array_mut) {
            for message in messages {
                clean_message(message);
            }
        }
        serde_json::to_string(&root)
            .map(String::into_bytes)
            .map_err(|err| err.to_string())
    }
}

/// Clean one message in place if it is eligible.
///
/// Eligible means: an object with a string `role` other than `"system"` or
/// `"developer"`, and no `"tool_calls"` key. Only `"content"` is modified,
/// so keys such as `"reasoning_signature"` and `"thinking"` are never
/// touched.
fn clean_message(message: &mut Value) {
    let Some(obj) = message.as_object_mut() else {
        return;
    };
    let eligible = obj
        .get("role")
        .and_then(Value::as_str)
        .is_some_and(|role| role != "system" && role != "developer")
        && !obj.contains_key("tool_calls");
    if !eligible {
        return;
    }
    let Some(content) = obj.get_mut("content") else {
        return;
    };
    match content {
        Value::String(text) => {
            let cleaned = clean_text(text);
            *text = cleaned;
        }
        Value::Array(parts) => {
            for part in parts {
                if let Value::Object(part_object) = part
                    && part_object.get("type").and_then(Value::as_str) == Some("text")
                    && let Some(Value::String(text)) = part_object.get_mut("text")
                {
                    let cleaned = clean_text(text);
                    *text = cleaned;
                }
            }
        }
        _ => {}
    }
}

/// Clean one text block deterministically:
///
/// - split on `'\n'`, stripping one trailing `'\r'` per line;
/// - per line, trim trailing whitespace, preserve leading whitespace
///   verbatim, and collapse each internal run of spaces/tabs to one space;
/// - drop a line identical to the previous kept line (this also collapses
///   consecutive blank lines to a single blank line);
/// - drop leading and trailing empty lines;
/// - join with `'\n'` and no trailing newline.
fn clean_text(text: &str) -> String {
    let mut kept: Vec<String> = Vec::new();
    for raw_line in text.split('\n') {
        let line = raw_line.strip_suffix('\r').unwrap_or(raw_line);
        let cleaned = clean_line(line);
        if kept
            .last()
            .is_some_and(|previous| previous.as_str() == cleaned.as_str())
        {
            continue;
        }
        kept.push(cleaned);
    }
    let start = kept
        .iter()
        .position(|line| !line.is_empty())
        .unwrap_or(kept.len());
    let end = kept
        .iter()
        .rposition(|line| !line.is_empty())
        .map_or(start, |index| index + 1);
    kept[start..end].join("\n")
}

/// Clean a single line: trim trailing whitespace, preserve the leading
/// whitespace run verbatim, collapse later space/tab runs to one space.
fn clean_line(line: &str) -> String {
    let trimmed_end = line.trim_end();
    let mut cleaned = String::with_capacity(trimmed_end.len());
    let mut in_leading_whitespace = true;
    let mut in_whitespace_run = false;
    for ch in trimmed_end.chars() {
        if matches!(ch, ' ' | '\t') {
            if in_leading_whitespace {
                cleaned.push(ch);
            } else if !in_whitespace_run {
                cleaned.push(' ');
                in_whitespace_run = true;
            }
        } else {
            in_leading_whitespace = false;
            in_whitespace_run = false;
            cleaned.push(ch);
        }
    }
    cleaned
}

#[cfg(test)]
mod tests {
    use super::*;

    fn compress_value(input: &Value) -> Value {
        let body = serde_json::to_string(input).expect("test input must serialize");
        let out = LiteEngine::new()
            .compress(body.as_bytes(), CompressionMode::Standard, "")
            .expect("engine must not fail on valid JSON input");
        serde_json::from_slice(&out).expect("engine output must be valid JSON")
    }

    fn message_content(root: &Value, index: usize) -> &str {
        root["messages"][index]["content"]
            .as_str()
            .expect("content must be a string")
    }

    #[test]
    fn user_content_messy_is_cleaned() {
        let input = serde_json::json!({
            "messages": [
                {
                    "role": "user",
                    "content": "alpha   beta\nalpha beta\n\n\n\ngamma  delta"
                }
            ]
        });
        let output = compress_value(&input);
        assert_eq!(
            message_content(&output, 0),
            "alpha beta\n\ngamma delta"
        );
    }

    #[test]
    fn system_and_developer_contents_are_unchanged() {
        let messy = "keep   me\nkeep me\n\n\ntrailing  ";
        let input = serde_json::json!({
            "messages": [
                { "role": "system", "content": messy },
                { "role": "developer", "content": messy }
            ]
        });
        let output = compress_value(&input);
        assert_eq!(message_content(&output, 0), messy);
        assert_eq!(message_content(&output, 1), messy);
    }

    #[test]
    fn message_with_tool_calls_is_unchanged() {
        let messy = "messy   content\nmessy content";
        let arguments = "{\"x\":  1}";
        let input = serde_json::json!({
            "messages": [
                {
                    "role": "assistant",
                    "content": messy,
                    "tool_calls": [
                        {
                            "id": "call_1",
                            "type": "function",
                            "function": { "name": "f", "arguments": arguments }
                        }
                    ]
                }
            ]
        });
        let output = compress_value(&input);
        assert_eq!(message_content(&output, 0), messy);
        assert_eq!(
            output["messages"][0]["tool_calls"][0]["function"]["arguments"].as_str(),
            Some(arguments)
        );
    }

    #[test]
    fn tools_and_reasoning_signature_are_unchanged() {
        let description = "  messy   desc  \n\ndesc ";
        let signature = "  keep   signature ";
        let thinking = "  keep   thinking ";
        let input = serde_json::json!({
            "tools": [
                {
                    "type": "function",
                    "function": { "name": "f", "description": description }
                }
            ],
            "messages": [
                {
                    "role": "user",
                    "content": "alpha   beta\nalpha beta",
                    "reasoning_signature": signature,
                    "thinking": thinking
                }
            ]
        });
        let output = compress_value(&input);
        // The engine ran on the user content ...
        assert_eq!(message_content(&output, 0), "alpha beta");
        // ... but tool definitions and protected keys keep their exact text.
        assert_eq!(
            output["tools"][0]["function"]["description"].as_str(),
            Some(description)
        );
        assert_eq!(
            output["messages"][0]["reasoning_signature"].as_str(),
            Some(signature)
        );
        assert_eq!(
            output["messages"][0]["thinking"].as_str(),
            Some(thinking)
        );
    }

    #[test]
    fn content_array_text_part_is_cleaned_other_parts_untouched() {
        let input = serde_json::json!({
            "messages": [
                {
                    "role": "user",
                    "content": [
                        { "type": "text", "text": "alpha   beta\nalpha beta" },
                        { "type": "thinking", "thinking": "  keep   me " },
                        {
                            "type": "image_url",
                            "image_url": { "url": "https://example.com/a  b.png" }
                        }
                    ]
                }
            ]
        });
        let output = compress_value(&input);
        let parts = &output["messages"][0]["content"];
        assert_eq!(parts[0]["text"].as_str(), Some("alpha beta"));
        assert_eq!(parts[1], input["messages"][0]["content"][1]);
        assert_eq!(parts[2], input["messages"][0]["content"][2]);
    }

    #[test]
    fn non_json_body_is_returned_unchanged() {
        let body = b"hello   ";
        let out = LiteEngine::new()
            .compress(body, CompressionMode::Standard, "")
            .expect("non-JSON input must not be an error");
        assert_eq!(out, body.to_vec());
    }

    #[test]
    fn root_not_object_is_returned_unchanged() {
        let body = b"[1, 2, 3]";
        let out = LiteEngine::new()
            .compress(body, CompressionMode::Standard, "")
            .expect("non-object JSON input must not be an error");
        assert_eq!(out, body.to_vec());
    }

    #[test]
    fn message_without_role_is_unchanged() {
        let messy = "messy   content\nmessy content";
        let input = serde_json::json!({
            "messages": [{ "content": messy }]
        });
        let output = compress_value(&input);
        assert_eq!(message_content(&output, 0), messy);
    }

    #[test]
    fn already_clean_body_output_equals_input() {
        let input = serde_json::json!({
            "messages": [{ "role": "user", "content": "alpha beta" }]
        });
        let output = compress_value(&input);
        assert_eq!(output, input);
    }

    #[test]
    fn clean_text_collapses_internal_whitespace_and_preserves_leading() {
        assert_eq!(
            clean_text("  hello   world  \nhello world"),
            "  hello world\nhello world"
        );
        assert_eq!(
            clean_text("\thello\t\tthere "),
            "\thello there"
        );
    }

    #[test]
    fn clean_text_dedups_consecutive_lines_and_drops_edge_blank_lines() {
        assert_eq!(
            clean_text("\n\nalpha   beta\nalpha beta\n\n\n\ngamma\n\n"),
            "alpha beta\n\ngamma"
        );
    }

    #[test]
    fn clean_text_strips_carriage_returns() {
        assert_eq!(
            clean_text("alpha\r\nalpha\r\n\r\nbeta\r"),
            "alpha\n\nbeta"
        );
    }

    #[test]
    fn clean_text_all_blank_becomes_empty() {
        assert_eq!(clean_text("  \n\n\t"), "");
        assert_eq!(clean_text(""), "");
    }
}
