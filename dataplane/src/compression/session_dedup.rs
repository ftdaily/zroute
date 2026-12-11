//! Cross-message duplicate-block replacement within a single request body.
//!
//! Later occurrences of a long contiguous block (at least 3 lines and at
//! least 80 joined chars, at most 50 lines) in eligible messages are
//! replaced by one short reference line carrying a SHA-256 prefix of the
//! block text. The first eligible occurrence is always emitted verbatim,
//! so the referenced text remains present earlier in the same body.

use std::collections::HashMap;

use sha2::{Digest, Sha256};

use super::CompressionEngine;
use crate::pb::CompressionMode;

/// Minimum number of lines in a deduplicated block.
const MIN_BLOCK_LINES: usize = 3;
/// Maximum number of lines in a deduplicated block.
const MAX_BLOCK_LINES: usize = 50;
/// Minimum joined length, in Unicode scalar values, of a deduplicated block.
const MIN_BLOCK_CHARS: usize = 80;

/// Replaces repeated long text blocks across messages with reference lines.
///
/// The seen-block registry is built per `compress` call from the body being
/// processed, so no state is shared between requests. `CompressionMode` and
/// `preset` are intentionally ignored: whether two blocks are identical is
/// structural and does not vary with compression aggressiveness or a named
/// preset, and the block thresholds are fixed constants of this engine.
#[derive(Debug, Default)]
pub struct SessionDedupEngine;

impl SessionDedupEngine {
    /// Creates a new engine. It holds no configuration or retained state.
    pub fn new() -> Self {
        Self
    }
}

impl CompressionEngine for SessionDedupEngine {
    fn compress(
        &self,
        body: &[u8],
        _mode: CompressionMode,
        _preset: &str,
    ) -> Result<Vec<u8>, String> {
        let mut root: serde_json::Value = match serde_json::from_slice(body) {
            Ok(value) => value,
            Err(_) => return Ok(body.to_vec()),
        };
        if !root.is_object() {
            return Ok(body.to_vec());
        }

        let mut seen: HashMap<String, String> = HashMap::new();
        if let Some(messages) = root
            .get_mut("messages")
            .and_then(serde_json::Value::as_array_mut)
        {
            for message in messages.iter_mut() {
                let Some(object) = message.as_object() else {
                    continue;
                };
                // Ineligible messages are never touched and their content
                // never enters the seen-block registry.
                if object.contains_key("tool_calls") {
                    continue;
                }
                let eligible = object
                    .get("role")
                    .and_then(serde_json::Value::as_str)
                    .is_some_and(|role| role != "system" && role != "developer");
                if !eligible {
                    continue;
                }
                dedup_message_content(message, &mut seen);
            }
        }

        serde_json::to_string(&root)
            .map(String::into_bytes)
            .map_err(|error| error.to_string())
    }
}

/// Rewrites only the `content` text of one eligible message.
///
/// String content is deduplicated directly; array content has each part
/// whose `type` is `"text"` and whose `text` is a string deduplicated.
/// All other keys (including `reasoning_signature`, `thinking`, and
/// `tool_calls`) and all other parts are left untouched.
fn dedup_message_content(message: &mut serde_json::Value, seen: &mut HashMap<String, String>) {
    let Some(content) = message.get_mut("content") else {
        return;
    };
    match content {
        serde_json::Value::String(text) => {
            *text = dedup_text(text, seen);
        }
        serde_json::Value::Array(parts) => {
            for part in parts.iter_mut() {
                if part.get("type").and_then(serde_json::Value::as_str) != Some("text") {
                    continue;
                }
                if let Some(serde_json::Value::String(text)) = part.get_mut("text") {
                    *text = dedup_text(text, seen);
                }
            }
        }
        _ => {}
    }
}

/// Deduplicates one text against the shared `seen` registry.
///
/// Scan order is deterministic: at each position the longest previously
/// seen block starting there (3 to 50 lines) wins. If none matches, every
/// candidate block starting there whose joined text is at least 80 chars
/// is registered, and the current line is emitted verbatim. Registering
/// before emitting the line keeps the first occurrence of a block verbatim;
/// only later starting positions can match.
fn dedup_text(text: &str, seen: &mut HashMap<String, String>) -> String {
    let lines: Vec<&str> = text.split('\n').collect();
    let mut emitted: Vec<String> = Vec::with_capacity(lines.len());
    let mut i = 0;
    while i < lines.len() {
        let max_end = (i + MAX_BLOCK_LINES).min(lines.len());

        let mut matched: Option<(usize, String)> = None;
        if max_end >= i + MIN_BLOCK_LINES {
            for end in (i + MIN_BLOCK_LINES..=max_end).rev() {
                let block = lines[i..end].join("\n");
                if let Some(reference) = seen.get(&block) {
                    matched = Some((end, reference.clone()));
                    break;
                }
            }
        }
        if let Some((end, reference)) = matched {
            emitted.push(reference);
            i = end;
            continue;
        }

        if max_end >= i + MIN_BLOCK_LINES {
            for end in i + MIN_BLOCK_LINES..=max_end {
                let block = lines[i..end].join("\n");
                if block.chars().count() >= MIN_BLOCK_CHARS && !seen.contains_key(&block) {
                    let reference = ref_line_for(&block);
                    seen.insert(block, reference);
                }
            }
        }
        emitted.push(lines[i].to_string());
        i += 1;
    }
    emitted.join("\n")
}

/// Builds the replacement line for a block: the first 24 lowercase hex
/// chars of the SHA-256 of the block's bytes, wrapped in a marker.
fn ref_line_for(block: &str) -> String {
    let digest = Sha256::digest(block.as_bytes());
    let hex: String = digest.iter().map(|byte| format!("{byte:02x}")).collect();
    let prefix: String = hex.chars().take(24).collect();
    format!("[dedup:ref sha={prefix}]")
}

#[cfg(test)]
mod tests {
    use super::*;
    use sha2::{Digest, Sha256};

    // Each block line is 7 words of 5 chars plus 6 spaces: 41 chars.
    const BLOCK_LINE_1: &str = "alpha alpha alpha alpha alpha alpha alpha";
    const BLOCK_LINE_2: &str = "bravo bravo bravo bravo bravo bravo bravo";
    const BLOCK_LINE_3: &str = "delta delta delta delta delta delta delta";

    fn block_text() -> String {
        // 41 + 1 + 41 + 1 + 41 = 125 chars across 3 lines.
        [BLOCK_LINE_1, BLOCK_LINE_2, BLOCK_LINE_3].join("\n")
    }

    fn expected_ref(block: &str) -> String {
        let digest = Sha256::digest(block.as_bytes());
        let hex: String = digest.iter().map(|byte| format!("{byte:02x}")).collect();
        let prefix: String = hex.chars().take(24).collect();
        format!("[dedup:ref sha={prefix}]")
    }

    fn compress_body(body: &[u8]) -> Vec<u8> {
        SessionDedupEngine::new()
            .compress(body, CompressionMode::Standard, "")
            .expect("compress should succeed")
    }

    fn compress_value(value: &serde_json::Value) -> serde_json::Value {
        let body = serde_json::to_vec(value).expect("serialize input");
        let out = compress_body(&body);
        serde_json::from_slice(&out).expect("output should be valid JSON")
    }

    fn string_content(value: &serde_json::Value, index: usize) -> String {
        value["messages"][index]["content"]
            .as_str()
            .expect("string content")
            .to_string()
    }

    fn two_user_body() -> serde_json::Value {
        serde_json::json!({
            "messages": [
                {"role": "user", "content": format!("{}\nunique-tail-one", block_text())},
                {"role": "user", "content": format!("{}\nunique-tail-two", block_text())},
            ]
        })
    }

    #[test]
    fn two_user_messages_same_block_second_replaced_with_ref() {
        assert_eq!(BLOCK_LINE_1.chars().count(), 41);
        assert_eq!(block_text().chars().count(), 125);

        let first = format!("{}\nunique-tail-one", block_text());
        let out = compress_value(&two_user_body());

        assert_eq!(string_content(&out, 0), first);

        let expected = expected_ref(&block_text());
        let second = string_content(&out, 1);
        assert_eq!(second, format!("{expected}\nunique-tail-two"));
        assert!(second.starts_with(&expected));
        assert!(second.contains("unique-tail-two"));
        assert!(!second.contains(&block_text()));
    }

    #[test]
    fn block_appears_once_in_whole_output() {
        let input = two_user_body();
        let body = serde_json::to_vec(&input).expect("serialize input");
        let out_text = String::from_utf8(compress_body(&body)).expect("output is UTF-8");

        // BLOCK_LINE_1 contains no JSON-escapable characters, so it appears
        // literally in the serialized output exactly once (first message).
        assert_eq!(out_text.matches(BLOCK_LINE_1).count(), 1);

        let out: serde_json::Value =
            serde_json::from_slice(out_text.as_bytes()).expect("output should be valid JSON");
        let block = block_text();
        let occurrences: usize = out["messages"]
            .as_array()
            .expect("messages array")
            .iter()
            .map(|message| {
                message["content"]
                    .as_str()
                    .expect("string content")
                    .matches(block.as_str())
                    .count()
            })
            .sum();
        assert_eq!(occurrences, 1);
    }

    #[test]
    fn two_line_block_is_not_replaced() {
        // 41 + 1 + 41 = 83 chars, but only 2 lines: below the line minimum.
        let two_lines = [BLOCK_LINE_1, BLOCK_LINE_2].join("\n");
        assert_eq!(two_lines.chars().count(), 83);

        let first = format!("{two_lines}\nunique-tail-one");
        let second = format!("{two_lines}\nunique-tail-two");
        let input = serde_json::json!({
            "messages": [
                {"role": "user", "content": first.clone()},
                {"role": "user", "content": second.clone()},
            ]
        });
        let out = compress_value(&input);

        assert_eq!(string_content(&out, 0), first);
        assert_eq!(string_content(&out, 1), second);
        assert!(!string_content(&out, 1).contains("[dedup:ref"));
    }

    #[test]
    fn three_line_block_under_80_chars_is_not_replaced() {
        // Each short line is 17 chars; joined: 17 + 1 + 17 + 1 + 17 = 53 < 80.
        let short_block = ["alpha alpha alpha", "bravo bravo bravo", "delta delta delta"].join("\n");
        assert_eq!(short_block.chars().count(), 53);

        let input = serde_json::json!({
            "messages": [
                {"role": "user", "content": short_block.clone()},
                {"role": "user", "content": short_block.clone()},
            ]
        });
        let out = compress_value(&input);

        assert_eq!(string_content(&out, 0), short_block);
        assert_eq!(string_content(&out, 1), short_block);
        assert!(!string_content(&out, 1).contains("[dedup:ref"));
    }

    #[test]
    fn system_and_developer_messages_neither_replaced_nor_seeded() {
        let block = block_text();
        let developer = format!("{block}\ndeveloper-tail");
        let system_first = format!("{block}\nsystem-tail");
        let user = format!("{block}\nuser-tail");
        let system_second = format!("{block}\nsecond-system-tail");
        let input = serde_json::json!({
            "messages": [
                {"role": "developer", "content": developer.clone()},
                {"role": "system", "content": system_first.clone()},
                {"role": "user", "content": user.clone()},
                {"role": "system", "content": system_second.clone()},
            ]
        });
        let out = compress_value(&input);

        // The user message is the first eligible occurrence, so it stays
        // verbatim; system/developer messages are never replaced, even
        // after the user message has seeded the registry.
        assert_eq!(string_content(&out, 0), developer);
        assert_eq!(string_content(&out, 1), system_first);
        assert_eq!(string_content(&out, 2), user);
        assert_eq!(string_content(&out, 3), system_second);
        for index in 0..4 {
            assert!(!string_content(&out, index).contains("[dedup:ref"));
        }
    }

    #[test]
    fn tool_calls_message_neither_replaced_nor_seeded() {
        let block = block_text();
        let tool_first = format!("{block}\ntool-tail-one");
        let user = format!("{block}\nuser-tail");
        let tool_second = format!("{block}\ntool-tail-two");
        let input = serde_json::json!({
            "messages": [
                {
                    "role": "assistant",
                    "content": tool_first.clone(),
                    "tool_calls": [
                        {"id": "call-1", "type": "function",
                         "function": {"name": "lookup", "arguments": "{}"}}
                    ]
                },
                {"role": "user", "content": user.clone()},
                {
                    "role": "assistant",
                    "content": tool_second.clone(),
                    "tool_calls": [
                        {"id": "call-2", "type": "function",
                         "function": {"name": "lookup", "arguments": "{}"}}
                    ]
                },
            ]
        });
        let out = compress_value(&input);

        assert_eq!(string_content(&out, 0), tool_first);
        assert_eq!(string_content(&out, 1), user);
        assert_eq!(string_content(&out, 2), tool_second);
        assert_eq!(out["messages"][0]["tool_calls"], input["messages"][0]["tool_calls"]);
        assert_eq!(out["messages"][2]["tool_calls"], input["messages"][2]["tool_calls"]);
        for index in 0..3 {
            assert!(!string_content(&out, index).contains("[dedup:ref"));
        }
    }

    #[test]
    fn same_block_three_times_second_and_third_replaced() {
        let block = block_text();
        let first = format!("{block}\ntail-one");
        let second = format!("{block}\ntail-two");
        let third = format!("{block}\ntail-three");
        let input = serde_json::json!({
            "messages": [
                {"role": "user", "content": first.clone()},
                {"role": "user", "content": second.clone()},
                {"role": "user", "content": third.clone()},
            ]
        });
        let out = compress_value(&input);

        let expected = expected_ref(&block);
        assert_eq!(string_content(&out, 0), first);
        assert_eq!(string_content(&out, 1), format!("{expected}\ntail-two"));
        assert_eq!(string_content(&out, 2), format!("{expected}\ntail-three"));
    }

    #[test]
    fn non_consecutive_block_lines_are_unchanged() {
        let first = block_text();
        let second = format!(
            "{BLOCK_LINE_1}\ninterleaving filler line between parts\n{BLOCK_LINE_2}\n{BLOCK_LINE_3}"
        );
        let input = serde_json::json!({
            "messages": [
                {"role": "user", "content": first.clone()},
                {"role": "user", "content": second.clone()},
            ]
        });
        let out = compress_value(&input);

        assert_eq!(string_content(&out, 0), first);
        assert_eq!(string_content(&out, 1), second);
        assert!(!string_content(&out, 1).contains("[dedup:ref"));
    }

    #[test]
    fn non_json_body_and_non_object_root_are_returned_unchanged() {
        let engine = SessionDedupEngine::new();
        let body = b"not json {";
        assert_eq!(
            engine
                .compress(body, CompressionMode::Standard, "")
                .expect("compress should succeed"),
            body.to_vec()
        );

        let array_body = b"[1,2,3]";
        assert_eq!(
            engine
                .compress(array_body, CompressionMode::Standard, "")
                .expect("compress should succeed"),
            array_body.to_vec()
        );
    }

    #[test]
    fn body_without_messages_array_is_value_equal() {
        let input = serde_json::json!({"model": "test-model", "input": "hello"});
        assert_eq!(compress_value(&input), input);

        let input = serde_json::json!({"messages": "not-an-array", "model": "test-model"});
        assert_eq!(compress_value(&input), input);
    }

    #[test]
    fn content_array_text_part_is_deduplicated() {
        let block = block_text();
        let first = format!("{block}\ntail-one");
        let input = serde_json::json!({
            "messages": [
                {"role": "user", "content": first.clone()},
                {"role": "user", "content": [
                    {"type": "text", "text": format!("{block}\ntail-two")},
                    {"type": "image_url",
                     "image_url": {"url": "https://example.invalid/image.png"}},
                    {"type": "text", "text": "a trailing note"},
                ]},
            ]
        });
        let out = compress_value(&input);

        assert_eq!(string_content(&out, 0), first);

        let expected = expected_ref(&block);
        assert_eq!(
            out["messages"][1]["content"][0]["text"].as_str().expect("text part"),
            format!("{expected}\ntail-two")
        );
        // Non-text parts and other text parts are untouched.
        assert_eq!(
            out["messages"][1]["content"][1],
            input["messages"][1]["content"][1]
        );
        assert_eq!(
            out["messages"][1]["content"][2]["text"].as_str().expect("text part"),
            "a trailing note"
        );
    }
}
