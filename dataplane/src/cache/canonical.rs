use std::collections::BTreeMap;
use std::fmt;

use serde::de::{self, MapAccess, SeqAccess, Visitor};
use serde::{Deserialize, Deserializer};
use sha2::{Digest, Sha256};

/// Errors mapped to `INVALID_ARGUMENT` by the gRPC layer.
#[derive(Debug, thiserror::Error)]
pub enum CanonicalError {
    #[error("body is not valid UTF-8")]
    InvalidUtf8,
    #[error("body is not valid JSON: {0}")]
    InvalidJson(String),
    #[error("duplicate object key: {0}")]
    DuplicateKey(String),
    #[error("number outside RFC 8785 domain (non-finite)")]
    NonFiniteNumber,
}

#[derive(Debug, Clone, PartialEq)]
pub struct CanonicalHashOutput {
    pub hash: String,
    pub canonical_len: u64,
    pub canonical_json: String,
}

/// Marker prefix embedded in the custom serde error for a duplicate key.
/// Format: `DUPLICATE_KEY:<byte-len>:<key>` (length prefix makes extraction
/// robust even if the key contains `:` or ` at line `).
const DUPLICATE_KEY_PREFIX: &str = "DUPLICATE_KEY:";
/// Marker embedded in the custom serde error for a non-finite number.
const NON_FINITE_MARKER: &str = "NON_FINITE_NUMBER";

/// JSON value with ECMAScript (f64) number semantics and object entries
/// kept as an ordered pair list (serde_json's default `Map` would silently
/// drop earlier duplicate keys, so we parse manually instead).
#[derive(Debug, Clone, PartialEq)]
enum JsonValue {
    Null,
    Bool(bool),
    Number(f64),
    String(String),
    Array(Vec<JsonValue>),
    Object(Vec<(String, JsonValue)>),
}

fn checked_number<E>(v: f64) -> Result<JsonValue, E>
where
    E: de::Error,
{
    if v.is_finite() {
        Ok(JsonValue::Number(v))
    } else {
        Err(E::custom(NON_FINITE_MARKER))
    }
}

struct JsonVisitor;

#[allow(clippy::cast_precision_loss)]
impl<'de> Visitor<'de> for JsonVisitor {
    type Value = JsonValue;

    fn expecting(&self, formatter: &mut fmt::Formatter<'_>) -> fmt::Result {
        formatter.write_str("any valid JSON value")
    }

    fn visit_bool<E>(self, v: bool) -> Result<Self::Value, E>
    where
        E: de::Error,
    {
        Ok(JsonValue::Bool(v))
    }

    fn visit_none<E>(self) -> Result<Self::Value, E>
    where
        E: de::Error,
    {
        Ok(JsonValue::Null)
    }

    fn visit_unit<E>(self) -> Result<Self::Value, E>
    where
        E: de::Error,
    {
        Ok(JsonValue::Null)
    }

    fn visit_i64<E>(self, v: i64) -> Result<Self::Value, E>
    where
        E: de::Error,
    {
        checked_number(v as f64)
    }

    fn visit_i128<E>(self, v: i128) -> Result<Self::Value, E>
    where
        E: de::Error,
    {
        checked_number(v as f64)
    }

    fn visit_u64<E>(self, v: u64) -> Result<Self::Value, E>
    where
        E: de::Error,
    {
        checked_number(v as f64)
    }

    fn visit_u128<E>(self, v: u128) -> Result<Self::Value, E>
    where
        E: de::Error,
    {
        checked_number(v as f64)
    }

    fn visit_f64<E>(self, v: f64) -> Result<Self::Value, E>
    where
        E: de::Error,
    {
        checked_number(v)
    }

    fn visit_str<E>(self, v: &str) -> Result<Self::Value, E>
    where
        E: de::Error,
    {
        Ok(JsonValue::String(v.to_owned()))
    }

    fn visit_string<E>(self, v: String) -> Result<Self::Value, E>
    where
        E: de::Error,
    {
        Ok(JsonValue::String(v))
    }

    fn visit_seq<A>(self, mut seq: A) -> Result<Self::Value, A::Error>
    where
        A: SeqAccess<'de>,
    {
        let mut values = Vec::with_capacity(seq.size_hint().unwrap_or(0));
        while let Some(value) = seq.next_element()? {
            values.push(value);
        }
        Ok(JsonValue::Array(values))
    }

    fn visit_map<A>(self, mut map: A) -> Result<Self::Value, A::Error>
    where
        A: MapAccess<'de>,
    {
        let mut entries: Vec<(String, JsonValue)> =
            Vec::with_capacity(map.size_hint().unwrap_or(0));
        while let Some(key) = map.next_key::<String>()? {
            let value = map.next_value()?;
            if entries.iter().any(|(existing, _)| existing == &key) {
                return Err(<A::Error as de::Error>::custom(format!(
                    "{DUPLICATE_KEY_PREFIX}{}:{}",
                    key.len(),
                    key
                )));
            }
            entries.push((key, value));
        }
        Ok(JsonValue::Object(entries))
    }
}

impl<'de> Deserialize<'de> for JsonValue {
    fn deserialize<D>(deserializer: D) -> Result<Self, D::Error>
    where
        D: Deserializer<'de>,
    {
        deserializer.deserialize_any(JsonVisitor)
    }
}

fn extract_duplicate_key(msg: &str) -> Option<String> {
    let start = msg.find(DUPLICATE_KEY_PREFIX)? + DUPLICATE_KEY_PREFIX.len();
    let rest = &msg[start..];
    let colon = rest.find(':')?;
    let len: usize = rest[..colon].parse().ok()?;
    let key_start = colon + 1;
    let key_end = key_start.checked_add(len)?;
    if key_end <= rest.len() && rest.is_char_boundary(key_end) {
        return Some(rest[key_start..key_end].to_string());
    }
    // Fallback: everything up to serde_json's appended location suffix.
    let fallback = rest[key_start..].split(" at line ").next()?;
    Some(fallback.to_string())
}

fn map_parse_error(error: serde_json::Error) -> CanonicalError {
    let msg = error.to_string();
    if let Some(key) = extract_duplicate_key(&msg) {
        return CanonicalError::DuplicateKey(key);
    }
    // `1e999` surfaces either as `visit_f64(inf)` (handled via the marker
    // above) or as serde_json's own "number out of range" error, depending
    // on the input position; both mean a non-finite ECMAScript number here.
    if msg.contains(NON_FINITE_MARKER) || msg.contains("number out of range") {
        return CanonicalError::NonFiniteNumber;
    }
    CanonicalError::InvalidJson(msg)
}

/// Format `v` using the ECMAScript `Number::toString` algorithm (RFC 8785 §3.2.2).
///
/// # Errors
///
/// Returns [`CanonicalError::NonFiniteNumber`] for NaN or +/-infinity.
pub fn format_ecma_number(v: f64) -> Result<String, CanonicalError> {
    if !v.is_finite() {
        return Err(CanonicalError::NonFiniteNumber);
    }
    if v == 0.0 {
        // Covers -0.0, which ECMAScript also stringifies as "0".
        return Ok("0".to_string());
    }
    let sign = if v < 0.0 { "-" } else { "" };
    // Rust's LowerExp gives the shortest round-trip digits, e.g.
    // "1.2345e4", "1e21", "1e-3" — the same digit sequence ECMAScript picks.
    let sci = format!("{:e}", v.abs());
    let (mantissa, exp_str) = sci
        .split_once('e')
        .expect("Rust LowerExp format always contains 'e'");
    let exponent: i32 = exp_str
        .parse()
        .expect("Rust LowerExp exponent is always a valid i32");

    let mut digits = mantissa.replace('.', "");
    while digits.len() > 1 && digits.ends_with('0') {
        digits.pop();
    }
    // value = digits_as_int * 10^(n-k), where k = digit count, n = E + 1.
    let k = i32::try_from(digits.len()).unwrap_or(i32::MAX);
    let n = exponent + 1;

    let unsigned = if k <= n && n <= 21 {
        let zeros = usize::try_from(n - k).unwrap_or(0);
        format!("{digits}{}", "0".repeat(zeros))
    } else if 0 < n && n <= 21 {
        let idx = usize::try_from(n).unwrap_or(0);
        format!("{}.{}", &digits[..idx], &digits[idx..])
    } else if -6 < n && n <= 0 {
        let zeros = usize::try_from(-n).unwrap_or(0);
        format!("0.{}{digits}", "0".repeat(zeros))
    } else {
        let mantissa_str = if k == 1 {
            digits
        } else {
            format!("{}.{}", &digits[..1], &digits[1..])
        };
        let exp_val = n - 1;
        if exp_val >= 0 {
            format!("{mantissa_str}e+{exp_val}")
        } else {
            format!("{mantissa_str}e{exp_val}")
        }
    };

    Ok(if sign.is_empty() {
        unsigned
    } else {
        format!("{sign}{unsigned}")
    })
}

fn encode_string(s: &str, out: &mut String) -> Result<(), CanonicalError> {
    // serde_json string escaping is RFC 8785-compatible: it escapes
    // `"` and `\` plus control characters, and emits everything
    // else as raw UTF-8 (no Unicode normalization).
    let encoded = serde_json::to_string(s)
        .map_err(|error| CanonicalError::InvalidJson(error.to_string()))?;
    out.push_str(&encoded);
    Ok(())
}

fn encode_canonical(value: &JsonValue, out: &mut String) -> Result<(), CanonicalError> {
    match value {
        JsonValue::Null => out.push_str("null"),
        JsonValue::Bool(true) => out.push_str("true"),
        JsonValue::Bool(false) => out.push_str("false"),
        JsonValue::Number(number) => out.push_str(&format_ecma_number(*number)?),
        JsonValue::String(s) => encode_string(s, out)?,
        JsonValue::Array(values) => {
            out.push('[');
            for (index, item) in values.iter().enumerate() {
                if index > 0 {
                    out.push(',');
                }
                encode_canonical(item, out)?;
            }
            out.push(']');
        }
        JsonValue::Object(entries) => {
            // RFC 8785: sort keys by UTF-16 code units, NOT UTF-8 bytes.
            // (They differ for U+10000+ vs U+E000..=U+FFFF: a surrogate
            // pair starting 0xD800 sorts before U+E000.)
            let mut sorted: Vec<&(String, JsonValue)> = entries.iter().collect();
            sorted.sort_by(|a, b| a.0.encode_utf16().cmp(b.0.encode_utf16()));
            out.push('{');
            for (index, (key, item)) in sorted.iter().enumerate() {
                if index > 0 {
                    out.push(',');
                }
                encode_string(key, out)?;
                out.push(':');
                encode_canonical(item, out)?;
            }
            out.push('}');
        }
    }
    Ok(())
}

const HEX_DIGITS: &[u8; 16] = b"0123456789abcdef";

/// Parse `body` as JSON, canonically encode the envelope
/// `{schema, namespace, provider, model, hash_params, body}` per
/// RFC 8785, and return the lowercase-hex SHA-256 of the canonical bytes.
pub fn canonical_hash(
    body: &[u8],
    provider: &str,
    model: &str,
    namespace: &str,
    hash_params: &BTreeMap<String, String>,
) -> Result<CanonicalHashOutput, CanonicalError> {
    let text = std::str::from_utf8(body).map_err(|_| CanonicalError::InvalidUtf8)?;
    let parsed: JsonValue = serde_json::from_str(text).map_err(map_parse_error)?;

    let hash_params_value = JsonValue::Object(
        hash_params
            .iter()
            .map(|(key, value)| (key.clone(), JsonValue::String(value.clone())))
            .collect(),
    );
    let envelope = JsonValue::Object(vec![
        ("schema".to_string(), JsonValue::Number(1.0)),
        ("namespace".to_string(), JsonValue::String(namespace.to_string())),
        ("provider".to_string(), JsonValue::String(provider.to_string())),
        ("model".to_string(), JsonValue::String(model.to_string())),
        ("hash_params".to_string(), hash_params_value),
        ("body".to_string(), parsed),
    ]);

    let mut canonical_json = String::new();
    encode_canonical(&envelope, &mut canonical_json)?;

    let mut hasher = Sha256::new();
    hasher.update(canonical_json.as_bytes());
    let digest = hasher.finalize();
    let mut hash = String::with_capacity(64);
    for byte in digest {
        hash.push(HEX_DIGITS[(byte >> 4) as usize] as char);
        hash.push(HEX_DIGITS[(byte & 0x0f) as usize] as char);
    }

    let canonical_len = u64::try_from(canonical_json.len()).unwrap_or(u64::MAX);

    Ok(CanonicalHashOutput {
        hash,
        canonical_len,
        canonical_json,
    })
}

#[cfg(test)]
mod tests {
    use super::*;

    fn hash_with(
        body: &[u8],
        provider: &str,
        model: &str,
    ) -> Result<CanonicalHashOutput, CanonicalError> {
        canonical_hash(body, provider, model, "ns", &BTreeMap::new())
    }

    #[test]
    fn format_ecma_number_table() {
        // Expected values per ECMAScript Number::toString (verified by hand
        // against the spec algorithm: 1e21 is the first exponential form on
        // the high end, 1e-6 the last fixed form on the low end).
        let cases: &[(f64, &str)] = &[
            (0.0, "0"),
            (-0.0, "0"),
            (1.0, "1"),
            (-1.0, "-1"),
            (1.5, "1.5"),
            (4.50, "4.5"),
            (333_333_333.333_333_3, "333333333.3333333"),
            (1e30, "1e+30"),
            (1e21, "1e+21"),
            (1e-27, "1e-27"),
            (2e-3, "0.002"),
            (0.000001, "0.000001"),
            (1e-7, "1e-7"),
            (123456789.0, "123456789"),
            (1.7976931348623157e308, "1.7976931348623157e+308"),
        ];
        for &(input, expected) in cases {
            assert_eq!(
                format_ecma_number(input).expect("finite input must format"),
                expected,
                "input {input:?}"
            );
        }
    }

    #[test]
    fn format_ecma_number_rejects_non_finite() {
        for value in [f64::INFINITY, f64::NEG_INFINITY, f64::NAN] {
            assert!(matches!(
                format_ecma_number(value),
                Err(CanonicalError::NonFiniteNumber)
            ));
        }
    }

    #[test]
    fn utf16_code_unit_key_sorting() {
        // U+10000 encodes in UTF-16 as [0xD800, 0xDC00], which sorts BEFORE
        // U+E000 ([0xE000]) by code units, even though its UTF-8 bytes
        // (F0 90 80 80) sort AFTER U+E000's (EE 80 80).
        let value = JsonValue::Object(vec![
            ("\u{E000}".to_string(), JsonValue::Number(1.0)),
            ("\u{10000}".to_string(), JsonValue::Number(2.0)),
        ]);
        let mut encoded = String::new();
        encode_canonical(&value, &mut encoded).expect("finite numbers encode");
        assert_eq!(encoded, "{\"\u{10000}\":2,\"\u{E000}\":1}");

        // Same ordering through the full canonical_hash path / JSON parser.
        let body = "{\"\u{E000}\":1,\"\u{10000}\":2}";
        let out = hash_with(body.as_bytes(), "p", "m").expect("valid body must hash");
        let first = out
            .canonical_json
            .find('\u{10000}')
            .expect("U+10000 key present");
        let second = out
            .canonical_json
            .find('\u{E000}')
            .expect("U+E000 key present");
        assert!(first < second, "U+10000 key must sort first: {}", out.canonical_json);
    }

    #[test]
    fn duplicate_keys_rejected_at_any_depth() {
        match hash_with(b"{\"a\":1,\"a\":2}", "p", "m") {
            Err(CanonicalError::DuplicateKey(key)) => assert_eq!(key, "a"),
            other => panic!("expected DuplicateKey(\"a\"), got {other:?}"),
        }
        match hash_with(b"{\"a\":{\"b\":1,\"b\":2}}", "p", "m") {
            Err(CanonicalError::DuplicateKey(key)) => assert_eq!(key, "b"),
            other => panic!("expected DuplicateKey(\"b\"), got {other:?}"),
        }
    }

    #[test]
    fn invalid_utf8_json_and_non_finite_number() {
        match hash_with(&[0xFF], "p", "m") {
            Err(CanonicalError::InvalidUtf8) => {}
            other => panic!("expected InvalidUtf8, got {other:?}"),
        }
        match hash_with(b"{", "p", "m") {
            Err(CanonicalError::InvalidJson(_)) => {}
            other => panic!("expected InvalidJson, got {other:?}"),
        }
        // `1e999` overflows f64; assert NonFiniteNumber (implementation maps
        // both the visit_f64 marker path and serde_json's own
        // "number out of range" error to this variant).
        match hash_with(b"1e999", "p", "m") {
            Err(CanonicalError::NonFiniteNumber) => {}
            other => panic!("expected NonFiniteNumber, got {other:?}"),
        }
        // Literal NaN is not valid JSON at all.
        match hash_with(b"NaN", "p", "m") {
            Err(CanonicalError::InvalidJson(_)) => {}
            other => panic!("expected InvalidJson for NaN literal, got {other:?}"),
        }
    }

    #[test]
    fn provider_and_model_affect_hash() {
        let body = b"{\"hello\":\"world\"}";
        let base = hash_with(body, "p", "m").expect("valid body must hash");
        let again = hash_with(body, "p", "m").expect("valid body must hash");
        assert_eq!(base.hash, again.hash);
        assert_eq!(base.canonical_json, again.canonical_json);
        assert_eq!(base.canonical_len, again.canonical_len);
        assert_eq!(
            base.canonical_len,
            u64::try_from(base.canonical_json.len()).expect("len fits u64")
        );

        let other_provider = hash_with(body, "other-provider", "m").expect("valid body must hash");
        assert_ne!(base.hash, other_provider.hash);

        let other_model = hash_with(body, "p", "other-model").expect("valid body must hash");
        assert_ne!(base.hash, other_model.hash);
    }

    #[test]
    fn simple_golden_envelope() {
        // Hand-sorted envelope keys (UTF-16 code-unit order):
        // body < hash_params < model < namespace < provider < schema
        // => {"body":{},"hash_params":{},"model":"m","namespace":"ns","provider":"p","schema":1}
        let out = canonical_hash(b"{}", "p", "m", "ns", &BTreeMap::new())
            .expect("empty object must hash");
        assert_eq!(
            out.canonical_json,
            "{\"body\":{},\"hash_params\":{},\"model\":\"m\",\"namespace\":\"ns\",\"provider\":\"p\",\"schema\":1}"
        );
        assert_eq!(out.hash.len(), 64);
        assert!(out
            .hash
            .chars()
            .all(|c| c.is_ascii_digit() || ('a'..='f').contains(&c)));
        assert_eq!(
            out.canonical_len,
            u64::try_from(out.canonical_json.len()).expect("len fits u64")
        );
    }
}
