use std::collections::BTreeMap;
use std::sync::Arc;

pub mod headroom;
pub mod lite;
pub mod rtk;
pub mod session_dedup;
pub mod tool_schema;

use headroom::HeadroomEngine;
use lite::LiteEngine;
use rtk::RtkEngine;
use session_dedup::SessionDedupEngine;
use tool_schema::ToolSchemaEngine;

use crate::pb::{CompressionMode, CompressionStrategy, Outcome};

#[derive(Debug, thiserror::Error)]
pub enum CompressionError {
    #[error("invalid argument: {0}")]
    InvalidArgument(String),
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub struct CompressOutput {
    pub body: Vec<u8>,
    pub outcome: Outcome,
    pub bytes_before: u64,
    pub bytes_after: u64,
    pub tokens_before: u64,
    pub tokens_after: u64,
    pub detail: String,
}

pub trait CompressionEngine: Send + Sync {
    fn compress(
        &self,
        body: &[u8],
        mode: CompressionMode,
        preset: &str,
    ) -> Result<Vec<u8>, String>;
}

/// Build a passthrough output carrying the original body byte-for-byte.
///
/// `detail` must always be a static string chosen by this module: it must
/// never contain excerpts of `body` or engine-authored error text.
fn passthrough_output(body: &[u8], outcome: Outcome, detail: &str) -> CompressOutput {
    CompressOutput {
        body: body.to_vec(),
        outcome,
        bytes_before: body.len() as u64,
        bytes_after: body.len() as u64,
        tokens_before: 0,
        tokens_after: 0,
        detail: detail.to_string(),
    }
}

/// Measure tokens with the shared tokenizer (exact for known OpenAI models,
/// `ceil(chars/4)` fallback estimator otherwise). Compression bodies are
/// measured model-agnostically: the gate only needs a consistent before/
/// after comparison with the same estimator on both sides.
fn measure_tokens(body: &[u8]) -> u64 {
    let text = String::from_utf8_lossy(body).into_owned();
    crate::tokenizer::count_tokens("", "", &[text])
        .map(|out| u64::from(out.total_tokens))
        .unwrap_or(0)
}

fn passthrough_with_tokens(
    body: &[u8],
    outcome: Outcome,
    detail: &str,
    tokens: u64,
) -> CompressOutput {
    CompressOutput {
        body: body.to_vec(),
        outcome,
        bytes_before: body.len() as u64,
        bytes_after: body.len() as u64,
        tokens_before: tokens,
        tokens_after: tokens,
        detail: detail.to_string(),
    }
}

#[derive(Default)]
pub struct CompressionRegistry {
    engines: BTreeMap<i32, Arc<dyn CompressionEngine>>,
}

impl CompressionRegistry {
    pub fn new() -> Self {
        Self::default()
    }
    /// Phase 3 defaults: the five real v1 engines. Caveman (and any unknown
    /// strategy) is deliberately NOT registered and stays fail-open
    /// passthrough (`PASSTHROUGH_UNSUPPORTED`).
    pub fn with_defaults() -> Self {
        let mut registry = Self::new();
        registry.register(
            CompressionStrategy::Lite as i32,
            Arc::new(LiteEngine::new()),
        );
        registry.register(
            CompressionStrategy::ToolSchema as i32,
            Arc::new(ToolSchemaEngine::new()),
        );
        registry.register(
            CompressionStrategy::SessionDedup as i32,
            Arc::new(SessionDedupEngine::new()),
        );
        registry.register(
            CompressionStrategy::Headroom as i32,
            Arc::new(HeadroomEngine::new()),
        );
        registry.register(CompressionStrategy::Rtk as i32, Arc::new(RtkEngine::new()));
        registry
    }
    pub fn register(&mut self, strategy: i32, engine: Arc<dyn CompressionEngine>) {
        self.engines.insert(strategy, engine);
    }
    pub fn process(
        &self,
        strategy_raw: i32,
        mode: CompressionMode,
        preset: &str,
        body: &[u8],
        target_ratio: f32,
    ) -> Result<CompressOutput, CompressionError> {
        // Validate the budget FIRST, before any policy skip: an invalid
        // ratio is rejected even when compression would be skipped.
        // `-0.0 == 0.0` in IEEE 754, so negative zero is "no target".
        let valid_ratio = target_ratio == 0.0
            || (target_ratio.is_finite() && target_ratio > 0.0 && target_ratio <= 1.0);
        if !valid_ratio {
            return Err(CompressionError::InvalidArgument(format!(
                "target_ratio must be 0 or in (0, 1], got {target_ratio}"
            )));
        }

        let bytes_before = body.len() as u64;

        if mode == CompressionMode::Off
            || strategy_raw == CompressionStrategy::Passthrough as i32
        {
            return Ok(passthrough_output(
                body,
                Outcome::SkippedPolicy,
                "compression skipped by policy",
            ));
        }

        if let Some(engine) = self.engines.get(&strategy_raw) {
            // Token/fidelity gate (Phase 3): an engine result is applied
            // ONLY when it is valid JSON, does not grow the body, and the
            // tokenizer measures strictly fewer tokens. Every other path
            // returns the original bytes unchanged.
            return Ok(match engine.compress(body, mode, preset) {
                // Deliberately discard the engine's error text: it is
                // engine-authored and might echo body fragments.
                Err(_) => passthrough_with_tokens(
                    body,
                    Outcome::PassthroughError,
                    "engine error; passthrough",
                    measure_tokens(body),
                ),
                Ok(out) if out.as_slice() == body => passthrough_with_tokens(
                    body,
                    Outcome::SkippedPolicy,
                    "no eligible content changed; skipped",
                    measure_tokens(body),
                ),
                // Inflation guard: never return an enlarged body.
                Ok(out) if out.len() > body.len() => passthrough_with_tokens(
                    body,
                    Outcome::PassthroughError,
                    "engine output larger than input; passthrough",
                    measure_tokens(body),
                ),
                Ok(out) => {
                    let tokens_before = measure_tokens(body);
                    if serde_json::from_slice::<serde_json::Value>(&out).is_err() {
                        passthrough_with_tokens(
                            body,
                            Outcome::PassthroughError,
                            "engine output is not valid JSON; passthrough",
                            tokens_before,
                        )
                    } else {
                        let tokens_after = measure_tokens(&out);
                        if tokens_after < tokens_before {
                            CompressOutput {
                                bytes_after: out.len() as u64,
                                body: out,
                                outcome: Outcome::Applied,
                                bytes_before,
                                tokens_before,
                                tokens_after,
                                detail: "applied".to_string(),
                            }
                        } else {
                            passthrough_with_tokens(
                                body,
                                Outcome::SkippedPolicy,
                                "no token savings; skipped",
                                tokens_before,
                            )
                        }
                    }
                }
            });
        }

        Ok(passthrough_output(
            body,
            Outcome::PassthroughUnsupported,
            "unsupported compression strategy; passthrough",
        ))
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    struct FakeEngine {
        result: Result<Vec<u8>, String>,
    }

    impl CompressionEngine for FakeEngine {
        fn compress(
            &self,
            _body: &[u8],
            _mode: CompressionMode,
            _preset: &str,
        ) -> Result<Vec<u8>, String> {
            self.result.clone()
        }
    }

    fn registry_with_fake(result: Result<Vec<u8>, String>) -> CompressionRegistry {
        let mut registry = CompressionRegistry::new();
        registry.register(CompressionStrategy::Lite as i32, Arc::new(FakeEngine { result }));
        registry
    }

    #[test]
    fn mode_off_with_lite_strategy_is_skipped_by_policy() {
        let registry = CompressionRegistry::with_defaults();
        let body = b"hello";
        let out = registry
            .process(
                CompressionStrategy::Lite as i32,
                CompressionMode::Off,
                "",
                body,
                0.0,
            )
            .unwrap();

        assert_eq!(out.outcome, Outcome::SkippedPolicy);
        assert_eq!(out.body.as_slice(), body.as_slice());
        assert_eq!(out.detail, "compression skipped by policy");
        assert_eq!(out.bytes_before, body.len() as u64);
        assert_eq!(out.bytes_after, out.bytes_before);
        assert_eq!(out.tokens_before, 0);
        assert_eq!(out.tokens_after, 0);
    }

    #[test]
    fn passthrough_strategy_is_skipped_by_policy() {
        let registry = CompressionRegistry::with_defaults();
        let body = b"hello";
        let out = registry
            .process(
                CompressionStrategy::Passthrough as i32,
                CompressionMode::Standard,
                "",
                body,
                0.0,
            )
            .unwrap();

        assert_eq!(out.outcome, Outcome::SkippedPolicy);
        assert_eq!(out.body.as_slice(), body.as_slice());
        assert_eq!(out.detail, "compression skipped by policy");
        assert_eq!(out.bytes_before, body.len() as u64);
        assert_eq!(out.bytes_after, out.bytes_before);
    }

    #[test]
    fn lite_non_json_body_is_skipped_and_unchanged() {
        let registry = CompressionRegistry::with_defaults();
        // Trailing spaces must survive byte-for-byte. The Lite engine runs
        // (registered by default) but a non-JSON body is not eligible.
        let body = b"hello   ";
        let out = registry
            .process(
                CompressionStrategy::Lite as i32,
                CompressionMode::Standard,
                "",
                body,
                0.0,
            )
            .unwrap();

        assert_eq!(out.outcome, Outcome::SkippedPolicy);
        assert_eq!(out.body.as_slice(), body.as_slice());
        assert_eq!(out.detail, "no eligible content changed; skipped");
        assert_eq!(out.bytes_before, body.len() as u64);
        assert_eq!(out.bytes_after, body.len() as u64);
        // Fallback estimator: ceil(8 chars / 4) = 2; returned body = input.
        assert_eq!(out.tokens_before, 2);
        assert_eq!(out.tokens_after, 2);
    }

    #[test]
    fn caveman_with_default_registry_is_unsupported_and_unchanged() {
        let registry = CompressionRegistry::with_defaults();
        let body = b"hello   ";
        let out = registry
            .process(
                CompressionStrategy::Caveman as i32,
                CompressionMode::Standard,
                "",
                body,
                0.0,
            )
            .unwrap();

        assert_eq!(out.outcome, Outcome::PassthroughUnsupported);
        assert_eq!(out.body.as_slice(), body.as_slice());
        assert_eq!(out.bytes_before, body.len() as u64);
        assert_eq!(out.bytes_after, body.len() as u64);
        assert_eq!(out.tokens_before, 0);
        assert_eq!(out.tokens_after, 0);
    }

    #[test]
    fn all_five_v1_engines_are_registered_by_default() {
        let registry = CompressionRegistry::with_defaults();
        // "{}" is eligible JSON for every engine but changes nothing, so a
        // registered engine yields SKIPPED_POLICY (not UNSUPPORTED).
        for strategy in [
            CompressionStrategy::Lite,
            CompressionStrategy::ToolSchema,
            CompressionStrategy::SessionDedup,
            CompressionStrategy::Headroom,
            CompressionStrategy::Rtk,
        ] {
            let out = registry
                .process(strategy as i32, CompressionMode::Standard, "", b"{}", 0.0)
                .unwrap();
            assert_eq!(
                out.outcome,
                Outcome::SkippedPolicy,
                "{strategy:?} must be registered by default"
            );
            assert_eq!(out.body, b"{}");
        }
    }

    #[test]
    fn lite_applied_end_to_end_via_default_registry() {
        let registry = CompressionRegistry::with_defaults();
        let body = serde_json::to_string(&serde_json::json!({
            "messages": [{"role": "user", "content": "alpha beta\nalpha beta\nalpha beta\ngamma"}]
        }))
        .unwrap();
        let out = registry
            .process(
                CompressionStrategy::Lite as i32,
                CompressionMode::Standard,
                "",
                body.as_bytes(),
                0.0,
            )
            .unwrap();

        assert_eq!(out.outcome, Outcome::Applied);
        assert!(out.tokens_after < out.tokens_before);
        assert!(out.bytes_after < out.bytes_before);
        let parsed: serde_json::Value = serde_json::from_slice(&out.body).unwrap();
        assert_eq!(parsed["messages"][0]["content"], "alpha beta\ngamma");
    }

    #[test]
    fn tool_schema_applied_end_to_end_via_default_registry() {
        let registry = CompressionRegistry::with_defaults();
        let long_description = "d".repeat(200);
        let body = serde_json::to_string(&serde_json::json!({
            "tools": [{"type": "function", "function": {
                "name": "f", "title": "drop me", "x-vendor": 1,
                "description": long_description,
                "parameters": {"type": "object", "properties": {"q": {"type": "string"}}}
            }}]
        }))
        .unwrap();
        let out = registry
            .process(
                CompressionStrategy::ToolSchema as i32,
                CompressionMode::Standard,
                "",
                body.as_bytes(),
                0.0,
            )
            .unwrap();

        assert_eq!(out.outcome, Outcome::Applied);
        assert!(out.tokens_after < out.tokens_before);
        let parsed: serde_json::Value = serde_json::from_slice(&out.body).unwrap();
        let function = &parsed["tools"][0]["function"];
        assert_eq!(function["name"], "f");
        assert!(function.get("title").is_none());
        assert!(function.get("x-vendor").is_none());
        assert_eq!(function["description"].as_str().unwrap().chars().count(), 120);
    }

    #[test]
    fn headroom_applied_end_to_end_via_default_registry() {
        let registry = CompressionRegistry::with_defaults();
        let rows: Vec<serde_json::Value> = (0..8)
            .map(|i| serde_json::json!({"id": i, "name": format!("item-{i}")}))
            .collect();
        let content = serde_json::to_string(&rows).unwrap();
        let body = serde_json::to_string(&serde_json::json!({
            "messages": [{"role": "tool", "content": content}]
        }))
        .unwrap();
        let out = registry
            .process(
                CompressionStrategy::Headroom as i32,
                CompressionMode::Standard,
                "",
                body.as_bytes(),
                0.0,
            )
            .unwrap();

        assert_eq!(out.outcome, Outcome::Applied);
        assert!(out.tokens_after < out.tokens_before);
        let parsed: serde_json::Value = serde_json::from_slice(&out.body).unwrap();
        let text = parsed["messages"][0]["content"].as_str().unwrap();
        assert!(text.starts_with("[8]{id,name}:"), "got: {text}");
    }

    #[test]
    fn no_token_savings_is_skipped_with_original_body() {
        // Same-length valid-JSON output: fallback tokens 4 -> 4, no savings.
        let registry = registry_with_fake(Ok(b"{\"a\":\"yyyyyyyy\"}".to_vec()));
        let body = b"{\"a\":\"xxxxxxxx\"}";
        let out = registry
            .process(
                CompressionStrategy::Lite as i32,
                CompressionMode::Standard,
                "",
                body,
                0.0,
            )
            .unwrap();

        assert_eq!(out.outcome, Outcome::SkippedPolicy);
        assert_eq!(out.body.as_slice(), body.as_slice());
        assert_eq!(out.tokens_before, 4);
        assert_eq!(out.tokens_after, 4);
    }

    #[test]
    fn invalid_json_engine_output_is_passthrough_error() {
        let registry = registry_with_fake(Ok(b"not json!!".to_vec()));
        let body = b"{\"a\":\"hello world hello\"}";
        let out = registry
            .process(
                CompressionStrategy::Lite as i32,
                CompressionMode::Standard,
                "",
                body,
                0.0,
            )
            .unwrap();

        assert_eq!(out.outcome, Outcome::PassthroughError);
        assert_eq!(out.body.as_slice(), body.as_slice());
        assert_eq!(out.detail, "engine output is not valid JSON; passthrough");
    }

    #[test]
    fn unknown_strategy_is_unsupported_and_unchanged() {
        let registry = CompressionRegistry::with_defaults();
        let body = b"hello   ";
        let out = registry
            .process(999, CompressionMode::Standard, "", body, 0.0)
            .unwrap();

        assert_eq!(out.outcome, Outcome::PassthroughUnsupported);
        assert_eq!(out.body.as_slice(), body.as_slice());
        assert_eq!(out.bytes_before, body.len() as u64);
        assert_eq!(out.bytes_after, out.bytes_before);
    }

    #[test]
    fn unspecified_strategy_and_mode_are_unsupported() {
        let registry = CompressionRegistry::with_defaults();
        let body = b"hello";
        let out = registry
            .process(
                CompressionStrategy::Unspecified as i32,
                CompressionMode::Unspecified,
                "",
                body,
                0.0,
            )
            .unwrap();

        assert_eq!(out.outcome, Outcome::PassthroughUnsupported);
        assert_eq!(out.body.as_slice(), body.as_slice());
        assert_eq!(out.bytes_before, body.len() as u64);
        assert_eq!(out.bytes_after, out.bytes_before);
    }

    #[test]
    fn invalid_ratios_are_rejected_even_when_mode_is_off() {
        let registry = CompressionRegistry::with_defaults();
        for ratio in [-0.5, 1.5, f32::NAN, f32::INFINITY] {
            let result = registry.process(
                CompressionStrategy::Lite as i32,
                CompressionMode::Off,
                "",
                b"body",
                ratio,
            );
            assert!(
                matches!(result, Err(CompressionError::InvalidArgument(_))),
                "ratio {ratio} must be rejected before the policy skip"
            );
        }
    }

    #[test]
    fn valid_ratios_are_accepted() {
        let registry = CompressionRegistry::with_defaults();
        for ratio in [0.0, -0.0, 0.5, 1.0] {
            let result = registry.process(
                CompressionStrategy::Lite as i32,
                CompressionMode::Standard,
                "",
                b"body",
                ratio,
            );
            assert!(result.is_ok(), "ratio {ratio} must be accepted");
        }
    }

    #[test]
    fn shorter_valid_json_engine_output_is_applied() {
        let registry = registry_with_fake(Ok(b"{\"a\":\"hi\"}".to_vec()));
        let body = b"{\"a\":\"hello world hello world\"}";
        let out = registry
            .process(
                CompressionStrategy::Lite as i32,
                CompressionMode::Standard,
                "",
                body,
                0.0,
            )
            .unwrap();

        assert_eq!(out.outcome, Outcome::Applied);
        assert_eq!(out.body, b"{\"a\":\"hi\"}".to_vec());
        assert_eq!(out.detail, "applied");
        assert_eq!(out.bytes_before, body.len() as u64);
        assert_eq!(out.bytes_after, 10);
        assert!(out.bytes_after < out.bytes_before);
        // Fallback estimator: ceil(29/4)=8 -> ceil(10/4)=3.
        assert_eq!(out.tokens_before, 8);
        assert_eq!(out.tokens_after, 3);
    }

    #[test]
    fn larger_engine_output_is_passthrough_error_with_original_body() {
        let registry = registry_with_fake(Ok(b"much longer output".to_vec()));
        let body = b"short";
        let out = registry
            .process(
                CompressionStrategy::Lite as i32,
                CompressionMode::Standard,
                "",
                body,
                0.0,
            )
            .unwrap();

        assert_eq!(out.outcome, Outcome::PassthroughError);
        assert_eq!(out.body.as_slice(), body.as_slice());
        assert_eq!(out.detail, "engine output larger than input; passthrough");
        assert_eq!(out.bytes_before, body.len() as u64);
        assert_eq!(out.bytes_after, out.bytes_before);
        // "short" -> ceil(5/4)=2 tokens; returned body is the original.
        assert_eq!(out.tokens_before, 2);
        assert_eq!(out.tokens_after, 2);
    }

    #[test]
    fn engine_error_is_passthrough_error_with_original_body() {
        let registry =
            registry_with_fake(Err("boom: body fragment swordfish leaked".to_string()));
        let body = b"hello";
        let out = registry
            .process(
                CompressionStrategy::Lite as i32,
                CompressionMode::Standard,
                "",
                body,
                0.0,
            )
            .unwrap();

        assert_eq!(out.outcome, Outcome::PassthroughError);
        assert_eq!(out.body.as_slice(), body.as_slice());
        assert_eq!(out.detail, "engine error; passthrough");
        // Engine-authored error text must never be echoed into detail.
        assert!(!out.detail.contains("swordfish"));
        assert_eq!(out.bytes_before, body.len() as u64);
        assert_eq!(out.bytes_after, out.bytes_before);
        // "hello" -> ceil(5/4)=2 tokens; returned body is the original.
        assert_eq!(out.tokens_before, 2);
        assert_eq!(out.tokens_after, 2);
    }

    #[test]
    fn empty_body_with_lite_is_skipped() {
        let registry = CompressionRegistry::with_defaults();
        let out = registry
            .process(
                CompressionStrategy::Lite as i32,
                CompressionMode::Standard,
                "",
                b"",
                0.0,
            )
            .unwrap();

        assert_eq!(out.outcome, Outcome::SkippedPolicy);
        assert!(out.body.is_empty());
        assert_eq!(out.bytes_before, 0);
        assert_eq!(out.bytes_after, 0);
        assert_eq!(out.tokens_before, 0);
        assert_eq!(out.tokens_after, 0);
    }
}
