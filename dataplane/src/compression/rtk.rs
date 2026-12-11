//! RTK engine: deterministic cleaning of tool-result log text.
//!
//! Only `content` of messages with `role == "tool"` and no `tool_calls`
//! key is edited. Every other role, key (including `reasoning` /
//! `thinking`), and message shape is passed through untouched.

use std::collections::HashSet;

use serde_json::Value;

use super::CompressionEngine;
use crate::pb::CompressionMode;

/// RTK log-cleaning compression engine.
///
/// The cleaning pipeline is fixed and deterministic (strip ANSI escapes,
/// drop progress/build-noise lines, drop duplicate non-error lines), so
/// `mode` and `preset` are ignored: there is no intensity knob to vary.
/// Mode/preset selection happens upstream in the registry that routes a
/// request to this engine.
#[derive(Debug, Default, Clone, Copy)]
pub struct RtkEngine;

impl RtkEngine {
    pub fn new() -> Self {
        Self
    }
}

impl CompressionEngine for RtkEngine {
    fn compress(
        &self,
        body: &[u8],
        _mode: CompressionMode,
        _preset: &str,
    ) -> Result<Vec<u8>, String> {
        // `mode` / `preset` intentionally ignored; see the type docs.
        let mut root: Value = match serde_json::from_slice(body) {
            Ok(value) => value,
            Err(_) => return Ok(body.to_vec()),
        };
        if !root.is_object() {
            return Ok(body.to_vec());
        }
        if let Some(messages) = root.get_mut("messages").and_then(Value::as_array_mut) {
            for message in messages {
                clean_message_content(message);
            }
        }
        serde_json::to_string(&root)
            .map(String::into_bytes)
            .map_err(|err| err.to_string())
    }
}

/// Clean `content` of a single message, when it is an eligible tool message.
///
/// Eligible means `role == "tool"` and no `tool_calls` key. String content
/// is cleaned directly; array content has each `{"type": "text", "text": ..}`
/// part cleaned, and all other parts are left untouched. No other key on
/// the message is modified.
fn clean_message_content(message: &mut Value) {
    if message.get("role").and_then(Value::as_str) != Some("tool") {
        return;
    }
    if message.get("tool_calls").is_some() {
        return;
    }
    match message.get_mut("content") {
        Some(Value::String(text)) => {
            let cleaned = clean_log(text);
            *text = cleaned;
        }
        Some(Value::Array(parts)) => {
            for part in parts {
                if part.get("type").and_then(Value::as_str) != Some("text") {
                    continue;
                }
                if let Some(Value::String(text)) = part.get_mut("text") {
                    let cleaned = clean_log(text);
                    *text = cleaned;
                }
            }
        }
        _ => {}
    }
}

/// Clean one log text: strip ANSI escapes, then filter lines.
///
/// Lines are split on `'\n'` (a trailing `'\r'` is stripped from each) and
/// rejoined with `'\n'`, so a trailing newline is preserved. Per line, in
/// order: error lines are always kept verbatim; empty lines are always
/// kept and never deduplicated (only non-empty lines enter the seen set);
/// progress lines and `Compiling ` / `Downloading ` build-noise lines are
/// dropped; a non-empty line already seen is dropped as a duplicate.
fn clean_log(text: &str) -> String {
    let stripped = strip_ansi(text);
    let mut seen: HashSet<String> = HashSet::new();
    let mut kept: Vec<&str> = Vec::new();
    for raw in stripped.split('\n') {
        let line = raw.strip_suffix('\r').unwrap_or(raw);
        if is_error_line(line) {
            kept.push(line);
            continue;
        }
        if line.is_empty() {
            kept.push(line);
            continue;
        }
        let trimmed = line.trim();
        if is_progress_line(line)
            || trimmed.starts_with("Compiling ")
            || trimmed.starts_with("Downloading ")
        {
            continue;
        }
        if seen.contains(line) {
            continue;
        }
        seen.insert(line.to_string());
        kept.push(line);
    }
    kept.join("\n")
}

/// A line that must always be kept verbatim and never deduplicated: it
/// mentions an error/panic/traceback/exception (case-insensitive), contains
/// `FAIL`, or is a stack frame (`at ...` after leading whitespace).
fn is_error_line(line: &str) -> bool {
    let lower = line.trim().to_lowercase();
    lower.contains("error")
        || lower.contains("panic")
        || lower.contains("traceback")
        || lower.contains("exception")
        || line.contains("FAIL")
        || line.trim_start().starts_with("at ")
}

/// A line that is only progress-bar noise: a percentage combined with a
/// bar glyph / arrow / bracket pair, or a `Progress:` prefix.
fn is_progress_line(line: &str) -> bool {
    let trimmed = line.trim();
    (trimmed.contains('%')
        && (trimmed.contains('█')
            || trimmed.contains('▓')
            || trimmed.contains('▒')
            || trimmed.contains('░')
            || trimmed.contains("==>")
            || (trimmed.contains('[') && trimmed.contains(']'))))
        || trimmed.starts_with("Progress:")
}

/// Strip ANSI escape sequences with a simple char scanner.
///
/// Handles CSI (`ESC [` ... final byte `@`..=`~`), OSC (`ESC ]` ... `BEL`
/// or `ESC \` terminator), and short escapes (`ESC` plus one char; for
/// `(` / `)` one additional char, e.g. `ESC ( B`). A lone trailing `ESC`
/// is dropped. Unterminated CSI/OSC sequences consume the rest of the text.
fn strip_ansi(text: &str) -> String {
    let mut out = String::with_capacity(text.len());
    let mut chars = text.chars().peekable();
    while let Some(c) = chars.next() {
        if c != '\u{1b}' {
            out.push(c);
            continue;
        }
        match chars.peek().copied() {
            // Lone trailing ESC: dropped.
            None => {}
            Some('[') => {
                chars.next();
                for next in chars.by_ref() {
                    if ('@'..='~').contains(&next) {
                        break;
                    }
                }
            }
            Some(']') => {
                chars.next();
                loop {
                    match chars.next() {
                        None | Some('\u{7}') => break,
                        Some('\u{1b}') => {
                            if chars.peek() == Some(&'\\') {
                                chars.next();
                                break;
                            }
                        }
                        Some(_) => {}
                    }
                }
            }
            Some(next) => {
                chars.next();
                if next == '(' || next == ')' {
                    chars.next();
                }
            }
        }
    }
    out
}

#[cfg(test)]
mod tests {
    use super::*;

    fn compress_value(body: &Value) -> Value {
        let bytes = serde_json::to_vec(body).expect("fixture serializes");
        let out = RtkEngine::new()
            .compress(&bytes, CompressionMode::Off, "rtk")
            .expect("compress succeeds");
        serde_json::from_slice(&out).expect("output is valid JSON")
    }

    fn string_content(root: &Value, index: usize) -> String {
        root.get("messages")
            .and_then(Value::as_array)
            .and_then(|messages| messages.get(index))
            .and_then(|message| message.get("content"))
            .and_then(Value::as_str)
            .expect("string content")
            .to_string()
    }

    fn tool_body(content: &str) -> Value {
        serde_json::json!({
            "messages": [{ "role": "tool", "content": content }]
        })
    }

    #[test]
    fn ansi_csi_and_osc_stripped_from_tool_content() {
        let body = tool_body(
            "\u{1b}[31mred\u{1b}[0m normal \
             \u{1b}]8;;http://x\u{7}link\u{1b}]8;;\u{7} done",
        );
        let out = compress_value(&body);
        assert_eq!(string_content(&out, 0), "red normal link done");
    }

    #[test]
    fn content_array_text_parts_cleaned_only() {
        let body = serde_json::json!({
            "messages": [{
                "role": "tool",
                "content": [
                    { "type": "text", "text": "\u{1b}[31mhi\u{1b}[0m\nCompiling foo" },
                    { "type": "image_url", "text": "\u{1b}[31mkeep" },
                    { "type": "text" }
                ]
            }]
        });
        let out = compress_value(&body);
        let parts = out
            .get("messages")
            .and_then(Value::as_array)
            .and_then(|messages| messages.first())
            .and_then(|message| message.get("content"))
            .and_then(Value::as_array)
            .expect("content array");
        assert_eq!(
            parts
                .first()
                .and_then(|part| part.get("text"))
                .and_then(Value::as_str),
            Some("hi")
        );
        assert_eq!(
            parts
                .get(1)
                .and_then(|part| part.get("text"))
                .and_then(Value::as_str),
            Some("\u{1b}[31mkeep")
        );
    }

    #[test]
    fn compiling_and_downloading_lines_dropped() {
        let body = tool_body(
            "before\nCompiling foo v1.0\n  Compiling bar\nmiddle\nDownloading baz.tar.gz\nafter",
        );
        let out = compress_value(&body);
        assert_eq!(string_content(&out, 0), "before\nmiddle\nafter");
    }

    #[test]
    fn progress_lines_dropped() {
        let body =
            tool_body("start\n[=========>        ] 45%\n███░░░ 50%\nProgress: 10%\nend");
        let out = compress_value(&body);
        assert_eq!(string_content(&out, 0), "start\nend");
    }

    #[test]
    fn duplicate_info_line_deduped_non_consecutively() {
        let body = tool_body("INFO listening\nINFO ready\nINFO listening\nbetween\nINFO listening");
        let out = compress_value(&body);
        assert_eq!(
            string_content(&out, 0),
            "INFO listening\nINFO ready\nbetween"
        );
    }

    #[test]
    fn error_lines_preserved_and_never_deduped() {
        let content = "error: boom\nerror: boom\nFAIL test_x\nFAIL test_x\npanic: kaboom\npanic: kaboom\nTraceback (most recent call last):\nTraceback (most recent call last):\nException: bad\nException: bad\n    at foo::bar (file.rs:10)\n    at foo::bar (file.rs:10)";
        let out = compress_value(&tool_body(content));
        assert_eq!(string_content(&out, 0), content);
    }

    #[test]
    fn compiling_failed_with_error_kept() {
        let content = "Compiling failed with error: E0308\nnext";
        let out = compress_value(&tool_body(content));
        assert_eq!(string_content(&out, 0), content);
    }

    #[test]
    fn user_and_system_messages_unchanged() {
        let dirty = "\u{1b}[31mhi\u{1b}[0m\nCompiling foo";
        let body = serde_json::json!({
            "messages": [
                { "role": "system", "content": dirty },
                { "role": "user", "content": dirty },
                { "role": "tool", "content": dirty }
            ]
        });
        let out = compress_value(&body);
        assert_eq!(string_content(&out, 0), dirty);
        assert_eq!(string_content(&out, 1), dirty);
        assert_eq!(string_content(&out, 2), "hi");
    }

    #[test]
    fn tool_calls_message_unchanged() {
        let dirty = "\u{1b}[31mhi\u{1b}[0m\nCompiling foo";
        let body = serde_json::json!({
            "messages": [{
                "role": "tool",
                "tool_calls": [{ "id": "call_1" }],
                "content": dirty
            }]
        });
        let out = compress_value(&body);
        assert_eq!(string_content(&out, 0), dirty);
    }

    #[test]
    fn reasoning_keys_never_touched() {
        let dirty = "\u{1b}[31mhi\u{1b}[0m\nCompiling foo";
        let body = serde_json::json!({
            "messages": [{
                "role": "tool",
                "reasoning_content": dirty,
                "thinking": dirty,
                "content": dirty
            }]
        });
        let out = compress_value(&body);
        let message = out
            .get("messages")
            .and_then(Value::as_array)
            .and_then(|messages| messages.first())
            .expect("tool message");
        assert_eq!(
            message.get("reasoning_content").and_then(Value::as_str),
            Some(dirty)
        );
        assert_eq!(message.get("thinking").and_then(Value::as_str), Some(dirty));
        assert_eq!(string_content(&out, 0), "hi");
    }

    #[test]
    fn non_json_and_non_object_bodies_passthrough() {
        let engine = RtkEngine::new();
        let raw = b"this is not json {";
        let out = engine
            .compress(raw, CompressionMode::Off, "rtk")
            .expect("compress succeeds");
        assert_eq!(out, raw);
        let array_body = b"[1, 2, 3]";
        let out = engine
            .compress(array_body, CompressionMode::Off, "rtk")
            .expect("compress succeeds");
        assert_eq!(out, array_body);
    }

    #[test]
    fn already_clean_tool_content_value_equal() {
        let body = tool_body("all good\nsecond line");
        let out = compress_value(&body);
        assert_eq!(out, body);
    }

    #[test]
    fn clean_log_ansi_scanner_edges() {
        // Lone trailing ESC is dropped.
        assert_eq!(clean_log("hello\u{1b}"), "hello");
        // ESC ( B designator sequence is consumed whole.
        assert_eq!(clean_log("\u{1b}(Bhello"), "hello");
        assert_eq!(clean_log("a\u{1b}(Bb"), "ab");
        // OSC terminated by ST (ESC \) instead of BEL.
        assert_eq!(clean_log("\u{1b}]0;title\u{1b}\\visible"), "visible");
        // Unterminated CSI consumes the rest of the text.
        assert_eq!(clean_log("hi\u{1b}[31"), "hi");
        // CRLF line endings normalized; empty lines kept, never deduped.
        assert_eq!(clean_log("a\r\nb\r\n"), "a\nb\n");
        assert_eq!(clean_log("a\n\n\nb"), "a\n\n\nb");
    }
}
