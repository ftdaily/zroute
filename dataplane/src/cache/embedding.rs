pub const MAX_EMBEDDING_CHARS: usize = 12_000;

pub fn prepare_embedding_input(texts: &[String]) -> (String, bool) {
    let joined = texts.join("\n");
    if joined.chars().count() > MAX_EMBEDDING_CHARS {
        let clipped: String = joined.chars().take(MAX_EMBEDDING_CHARS).collect();
        (clipped, true)
    } else {
        (joined, false)
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn empty_slice_returns_empty_not_truncated() {
        let texts: Vec<String> = Vec::new();
        let (result, truncated) = prepare_embedding_input(&texts);
        assert_eq!(result, "");
        assert!(!truncated);
    }

    #[test]
    fn single_text_is_unchanged_without_trim() {
        let texts = vec!["  hello world  ".to_string()];
        let (result, truncated) = prepare_embedding_input(&texts);
        assert_eq!(result, "  hello world  ");
        assert!(!truncated);
    }

    #[test]
    fn multiple_texts_joined_with_newline() {
        let texts = vec!["a".to_string(), "b".to_string()];
        let (result, truncated) = prepare_embedding_input(&texts);
        assert_eq!(result, "a\nb");
        assert!(!truncated);
    }

    #[test]
    fn exactly_max_chars_not_truncated() {
        let text = "a".repeat(MAX_EMBEDDING_CHARS);
        let (result, truncated) = prepare_embedding_input(std::slice::from_ref(&text));
        assert_eq!(result, text);
        assert_eq!(result.chars().count(), MAX_EMBEDDING_CHARS);
        assert!(!truncated);
    }

    #[test]
    fn one_over_max_chars_truncated_to_max() {
        let text = "a".repeat(MAX_EMBEDDING_CHARS + 1);
        let (result, truncated) = prepare_embedding_input(&[text]);
        assert!(truncated);
        assert_eq!(result.chars().count(), MAX_EMBEDDING_CHARS);
        assert_eq!(result, "a".repeat(MAX_EMBEDDING_CHARS));
    }

    #[test]
    fn multibyte_chars_counted_as_scalars_not_bytes() {
        // '€' is 3 bytes and '😀' is 4 bytes, but each is one Unicode scalar.
        for ch in ['€', '😀'] {
            let text = ch.to_string().repeat(MAX_EMBEDDING_CHARS + 1);
            let (result, truncated) = prepare_embedding_input(&[text]);
            assert!(truncated, "expected truncation for {ch:?}");
            assert_eq!(result.chars().count(), MAX_EMBEDDING_CHARS);
            assert!(result.chars().all(|c| c == ch));
        }
    }

    #[test]
    fn join_then_clip_places_newline_at_boundary() {
        // Joined length is 11_999 + 1 (newline) + 1 = 12_001 chars, so the
        // first 12_000 chars are the x's followed by the joining newline.
        let texts = vec!["x".repeat(11_999), "y".to_string()];
        let (result, truncated) = prepare_embedding_input(&texts);
        assert!(truncated);
        let expected = format!("{}\n", "x".repeat(11_999));
        assert_eq!(result, expected);
        assert_eq!(result.chars().count(), MAX_EMBEDDING_CHARS);
        assert_eq!(result.chars().last(), Some('\n'));
        assert!(!result.ends_with('y'));
    }
}
