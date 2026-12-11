use tiktoken_rs::CoreBPE;

#[derive(Debug, thiserror::Error)]
pub enum TokenizerError {
    #[error("token count out of range: {0}")]
    OutOfRange(String),
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub struct TokenCountOutput {
    pub counts: Vec<u32>,
    pub total_tokens: u32,
    pub estimated: bool,
}

/// Resolve the exact BPE encoding for this call, or `None` for the
/// estimated fallback.
///
/// tiktoken-rs 0.12 has no `get_encoding(name)` / `Tiktoken` type: named
/// encodings are the `*_base()` constructors returning
/// `Result<CoreBPE>` (re-exported from `tiktoken_ext::openai_public`), and
/// `CoreBPE::encode_ordinary` does the counting. The hint match below is
/// the `get_encoding` equivalent over the canonical encoding names.
///
/// A non-empty hint selects the encoding by name only: an unsupported hint
/// yields `None` (fallback) even if `model` is known — it is never
/// reported as exact. A construction failure likewise yields `None`.
fn resolve_encoding(model: &str, tokenizer_hint: &str) -> Option<CoreBPE> {
    let hint = tokenizer_hint.trim();
    if !hint.is_empty() {
        return match hint {
            "cl100k_base" => tiktoken_rs::cl100k_base().ok(),
            "o200k_base" => tiktoken_rs::o200k_base().ok(),
            "o200k_harmony" => tiktoken_rs::o200k_harmony().ok(),
            "p50k_base" => tiktoken_rs::p50k_base().ok(),
            "p50k_edit" => tiktoken_rs::p50k_edit().ok(),
            "r50k_base" | "gpt2" => tiktoken_rs::r50k_base().ok(),
            _ => None,
        };
    }

    let model = model.to_lowercase();
    let mut chars = model.chars();
    let is_o_series = matches!(chars.next(), Some('o'))
        && matches!(chars.next(), Some(c) if c.is_ascii_digit());
    if model.starts_with("gpt-4o") || model.starts_with("chatgpt-4o") || is_o_series {
        tiktoken_rs::o200k_base().ok()
    } else if model.starts_with("gpt-4")
        || model.starts_with("gpt-3.5")
        || model.starts_with("text-embedding-3")
        || model.starts_with("text-embedding-ada-002")
    {
        tiktoken_rs::cl100k_base().ok()
    } else {
        None
    }
}

fn to_u32_count(value: u64) -> Result<u32, TokenizerError> {
    u32::try_from(value).map_err(|_| TokenizerError::OutOfRange(format!("{value}")))
}

fn checked_total(counts: &[u32]) -> Result<u32, TokenizerError> {
    counts
        .iter()
        .try_fold(0u32, |total, &count| total.checked_add(count))
        .ok_or_else(|| TokenizerError::OutOfRange("total exceeds u32::MAX".to_string()))
}

pub fn count_tokens(
    model: &str,
    tokenizer_hint: &str,
    texts: &[String],
) -> Result<TokenCountOutput, TokenizerError> {
    let encoding = resolve_encoding(model, tokenizer_hint);

    let mut counts = Vec::with_capacity(texts.len());
    let estimated = match &encoding {
        Some(bpe) => {
            for text in texts {
                let count = bpe.encode_ordinary(text).len() as u64;
                counts.push(to_u32_count(count)?);
            }
            false
        }
        None => {
            for text in texts {
                let char_count = text.chars().count() as u64;
                counts.push(to_u32_count(char_count.div_ceil(4))?);
            }
            !texts.is_empty()
        }
    };

    let total_tokens = checked_total(&counts)?;
    Ok(TokenCountOutput {
        counts,
        total_tokens,
        estimated,
    })
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn empty_slice_is_empty_and_not_estimated() {
        let out = count_tokens("gpt-4o-mini", "", &[]).unwrap();
        assert_eq!(out.counts, Vec::<u32>::new());
        assert_eq!(out.total_tokens, 0);
        assert!(!out.estimated);
    }

    #[test]
    fn exact_via_model_gpt_4o_mini() {
        let texts = vec!["hello world".to_string()];
        let out = count_tokens("gpt-4o-mini", "", &texts).unwrap();
        assert_eq!(out.counts, vec![2]);
        assert_eq!(out.total_tokens, 2);
        assert!(!out.estimated);
    }

    #[test]
    fn exact_via_hint_for_unknown_model() {
        let texts = vec!["hello world".to_string()];
        let out = count_tokens("unknown-model", "cl100k_base", &texts).unwrap();
        assert_eq!(out.counts, vec![2]);
        assert_eq!(out.total_tokens, 2);
        assert!(!out.estimated);
    }

    #[test]
    fn unknown_hint_falls_back_even_for_known_model() {
        let texts = vec!["abcdefgh".to_string()];
        let out = count_tokens("gpt-4o-mini", "bogus-encoding", &texts).unwrap();
        assert_eq!(out.counts, vec![2]);
        assert_eq!(out.total_tokens, 2);
        assert!(out.estimated);
    }

    #[test]
    fn fallback_model_uses_ceil_chars_over_four() {
        let texts = vec![
            "abcdefgh".to_string(),
            "abcde".to_string(),
            String::new(),
        ];
        let out = count_tokens("some-random-model", "", &texts).unwrap();
        assert_eq!(out.counts, vec![2, 2, 0]);
        assert_eq!(out.total_tokens, 4);
        assert!(out.estimated);
    }

    #[test]
    fn checked_total_rejects_overflow() {
        let err = checked_total(&[u32::MAX, 1]).unwrap_err();
        assert!(matches!(err, TokenizerError::OutOfRange(_)));
    }

    #[test]
    fn exact_counts_preserve_input_order() {
        let texts = vec![
            "hello world".to_string(),
            "hello".to_string(),
            String::new(),
        ];
        let out = count_tokens("gpt-4o-mini", "", &texts).unwrap();
        assert_eq!(out.counts, vec![2, 1, 0]);
        assert_eq!(out.total_tokens, 3);
        assert!(!out.estimated);
    }
}
