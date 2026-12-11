use std::cmp::Ordering;
use std::collections::HashMap;
use std::sync::Mutex;
use std::time::{Duration, Instant};

#[derive(Debug, thiserror::Error)]
pub enum SemanticError {
    #[error("invalid argument: {0}")]
    InvalidArgument(String),
}

#[derive(Debug, Clone, PartialEq)]
pub struct SemanticMatchData {
    pub entry_id: String,
    pub score: f32,
}

pub trait SemanticIndex: Send + Sync {
    fn search(
        &self,
        namespace: &str,
        vector: &[f32],
        threshold: f32,
        top_k: u32,
    ) -> Result<Vec<SemanticMatchData>, SemanticError>;
    fn upsert(
        &self,
        namespace: &str,
        entry_id: &str,
        vector: &[f32],
        ttl_seconds: u32,
    ) -> Result<(), SemanticError>;
    fn invalidate(&self, namespace: &str) -> Result<u64, SemanticError>;
}

struct Entry {
    vector: Vec<f32>,
    norm: f64,
    expires_at: Instant,
}

#[derive(Default)]
pub struct InMemorySemanticIndex {
    namespaces: Mutex<HashMap<String, HashMap<String, Entry>>>,
}

impl InMemorySemanticIndex {
    pub fn new() -> Self {
        Self {
            namespaces: Mutex::new(HashMap::new()),
        }
    }
}

fn invalid(message: &str) -> SemanticError {
    SemanticError::InvalidArgument(message.to_string())
}

fn validate_namespace(namespace: &str) -> Result<(), SemanticError> {
    if namespace.is_empty() {
        return Err(invalid("namespace must be non-empty"));
    }
    Ok(())
}

/// Validates a vector and returns its L2 norm computed in f64.
fn validate_vector(vector: &[f32]) -> Result<f64, SemanticError> {
    if vector.is_empty() {
        return Err(invalid("vector must be non-empty"));
    }
    if vector.iter().any(|value| !value.is_finite()) {
        return Err(invalid("vector must contain only finite values"));
    }
    let sum_sq: f64 = vector
        .iter()
        .map(|value| {
            let value = f64::from(*value);
            value * value
        })
        .sum();
    let norm = sum_sq.sqrt();
    if !norm.is_finite() || norm <= 0.0 {
        return Err(invalid("vector must have a finite nonzero norm"));
    }
    Ok(norm)
}

/// Removes expired entries from every namespace, dropping namespaces that
/// become empty so their previous dimension no longer constrains new vectors.
fn prune_expired(
    namespaces: &mut HashMap<String, HashMap<String, Entry>>,
    now: Instant,
) {
    namespaces.retain(|_, entries| {
        entries.retain(|_, entry| entry.expires_at > now);
        !entries.is_empty()
    });
}

/// The live dimension of a namespace, if it currently has any entries.
/// Invariant (enforced on upsert): all live entries share one dimension.
fn live_dimension(entries: &HashMap<String, Entry>) -> Option<usize> {
    entries.values().next().map(|entry| entry.vector.len())
}

impl SemanticIndex for InMemorySemanticIndex {
    fn search(
        &self,
        namespace: &str,
        vector: &[f32],
        threshold: f32,
        top_k: u32,
    ) -> Result<Vec<SemanticMatchData>, SemanticError> {
        validate_namespace(namespace)?;
        if !threshold.is_finite() || threshold < -1.0 || threshold > 1.0 {
            return Err(invalid("threshold must be finite and in [-1, 1]"));
        }
        if top_k == 0 {
            return Err(invalid("top_k must be greater than 0"));
        }
        let query_norm = validate_vector(vector)?;

        let mut namespaces = self
            .namespaces
            .lock()
            .expect("semantic index mutex poisoned");
        prune_expired(&mut namespaces, Instant::now());

        let Some(entries) = namespaces.get(namespace) else {
            return Ok(Vec::new());
        };
        if let Some(dimension) = live_dimension(entries)
            && dimension != vector.len()
        {
            return Err(SemanticError::InvalidArgument(format!(
                "vector dimension {} does not match namespace dimension {dimension}",
                vector.len()
            )));
        }

        let mut matches: Vec<SemanticMatchData> = entries
            .iter()
            .filter_map(|(entry_id, entry)| {
                let dot: f64 = vector
                    .iter()
                    .zip(entry.vector.iter())
                    .map(|(a, b)| f64::from(*a) * f64::from(*b))
                    .sum();
                let cosine = dot / (query_norm * entry.norm);
                let score = cosine.clamp(-1.0, 1.0) as f32;
                if score >= threshold {
                    Some(SemanticMatchData {
                        entry_id: entry_id.clone(),
                        score,
                    })
                } else {
                    None
                }
            })
            .collect();

        // Scores are finite by construction (validated inputs, clamped), so
        // partial_cmp only fails defensively; treat that as equal.
        matches.sort_by(|a, b| {
            b.score
                .partial_cmp(&a.score)
                .unwrap_or(Ordering::Equal)
                .then_with(|| a.entry_id.cmp(&b.entry_id))
        });
        matches.truncate(top_k as usize);
        Ok(matches)
    }

    fn upsert(
        &self,
        namespace: &str,
        entry_id: &str,
        vector: &[f32],
        ttl_seconds: u32,
    ) -> Result<(), SemanticError> {
        validate_namespace(namespace)?;
        if entry_id.is_empty() {
            return Err(invalid("entry_id must be non-empty"));
        }
        if ttl_seconds == 0 {
            return Err(invalid("ttl_seconds must be greater than 0"));
        }
        let norm = validate_vector(vector)?;

        let mut namespaces = self
            .namespaces
            .lock()
            .expect("semantic index mutex poisoned");
        prune_expired(&mut namespaces, Instant::now());

        if let Some(existing) = namespaces.get(namespace)
            && let Some(dimension) = live_dimension(existing)
            && dimension != vector.len()
        {
            return Err(SemanticError::InvalidArgument(format!(
                "vector dimension {} does not match namespace dimension {dimension}",
                vector.len()
            )));
        }

        let expires_at = Instant::now() + Duration::from_secs(u64::from(ttl_seconds));
        namespaces
            .entry(namespace.to_string())
            .or_default()
            .insert(
                entry_id.to_string(),
                Entry {
                    vector: vector.to_vec(),
                    norm,
                    expires_at,
                },
            );
        Ok(())
    }

    fn invalidate(&self, namespace: &str) -> Result<u64, SemanticError> {
        validate_namespace(namespace)?;

        let mut namespaces = self
            .namespaces
            .lock()
            .expect("semantic index mutex poisoned");
        // Prune first: expired entries are discarded silently and are NOT
        // counted as removed. Only live entries in the exact namespace count.
        prune_expired(&mut namespaces, Instant::now());
        Ok(namespaces
            .remove(namespace)
            .map(|entries| entries.len() as u64)
            .unwrap_or(0))
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    const EPS: f32 = 1e-6;

    fn assert_score(actual: f32, expected: f32) {
        assert!(
            (actual - expected).abs() < EPS,
            "expected score {expected}, got {actual}"
        );
    }

    fn expect_invalid<T: std::fmt::Debug>(result: Result<T, SemanticError>) {
        assert!(
            matches!(result, Err(SemanticError::InvalidArgument(_))),
            "expected InvalidArgument, got {result:?}"
        );
    }

    fn upsert_ok(
        index: &InMemorySemanticIndex,
        namespace: &str,
        entry_id: &str,
        vector: &[f32],
    ) {
        index
            .upsert(namespace, entry_id, vector, 60)
            .expect("upsert should succeed");
    }

    fn ids(matches: &[SemanticMatchData]) -> Vec<&str> {
        matches.iter().map(|m| m.entry_id.as_str()).collect()
    }

    #[test]
    fn upsert_and_search_basic_cosine_and_thresholds() {
        let index = InMemorySemanticIndex::new();
        upsert_ok(&index, "ns", "a", &[1.0, 0.0]);
        upsert_ok(&index, "ns", "b", &[0.0, 1.0]);

        let results = index
            .search("ns", &[1.0, 0.0], 0.0, 10)
            .expect("search should succeed");
        assert_eq!(ids(&results), ["a", "b"]);
        assert_score(results[0].score, 1.0);
        // Orthogonal vectors score 0.0, which is included at threshold 0.0.
        assert_score(results[1].score, 0.0);

        let filtered = index
            .search("ns", &[1.0, 0.0], 0.5, 10)
            .expect("search should succeed");
        assert_eq!(ids(&filtered), ["a"]);
        assert_score(filtered[0].score, 1.0);
    }

    #[test]
    fn cosine_is_magnitude_invariant() {
        let index = InMemorySemanticIndex::new();
        upsert_ok(&index, "ns", "a", &[5.0, 0.0]);

        let results = index
            .search("ns", &[2.0, 0.0], 0.0, 10)
            .expect("search should succeed");
        assert_eq!(ids(&results), ["a"]);
        assert_score(results[0].score, 1.0);
    }

    #[test]
    fn ordering_ties_broken_by_entry_id_ascending() {
        let index = InMemorySemanticIndex::new();
        upsert_ok(&index, "ns", "b", &[1.0, 0.0]);
        upsert_ok(&index, "ns", "a", &[2.0, 0.0]);

        let results = index
            .search("ns", &[1.0, 0.0], 0.0, 10)
            .expect("search should succeed");
        assert_eq!(ids(&results), ["a", "b"]);
        assert_score(results[0].score, 1.0);
        assert_score(results[1].score, 1.0);
    }

    #[test]
    fn top_k_limits_results() {
        let index = InMemorySemanticIndex::new();
        upsert_ok(&index, "ns", "a", &[1.0, 0.0]);
        upsert_ok(&index, "ns", "b", &[1.0, 0.0]);
        upsert_ok(&index, "ns", "c", &[1.0, 0.0]);

        let results = index
            .search("ns", &[1.0, 0.0], 0.0, 2)
            .expect("search should succeed");
        assert_eq!(results.len(), 2);
        assert_eq!(ids(&results), ["a", "b"]);
    }

    #[test]
    fn dimension_mismatch_rejected_per_namespace() {
        let index = InMemorySemanticIndex::new();
        upsert_ok(&index, "ns", "a", &[1.0, 0.0]);

        expect_invalid(index.upsert("ns", "b", &[1.0, 0.0, 0.0], 60));
        expect_invalid(index.search("ns", &[1.0, 0.0, 0.0], 0.0, 10));

        // A different namespace may use a different dimension.
        upsert_ok(&index, "other", "a", &[1.0, 0.0, 0.0]);
        let results = index
            .search("other", &[1.0, 0.0, 0.0], 0.0, 10)
            .expect("search in other namespace should succeed");
        assert_eq!(ids(&results), ["a"]);
    }

    #[test]
    fn invalid_vectors_rejected_on_search_and_upsert() {
        let index = InMemorySemanticIndex::new();
        let invalid_vectors: Vec<Vec<f32>> = vec![
            Vec::new(),
            vec![0.0, 0.0],
            vec![f32::NAN, 1.0],
            vec![f32::INFINITY, 1.0],
        ];
        for vector in &invalid_vectors {
            expect_invalid(index.search("ns", vector, 0.0, 10));
            expect_invalid(index.upsert("ns", "a", vector, 60));
        }
    }

    #[test]
    fn invalid_arguments_rejected() {
        let index = InMemorySemanticIndex::new();
        upsert_ok(&index, "ns", "a", &[1.0, 0.0]);

        for threshold in [f32::NAN, 1.5, -1.5] {
            expect_invalid(index.search("ns", &[1.0, 0.0], threshold, 10));
        }
        // Boundary thresholds are valid.
        assert!(index.search("ns", &[1.0, 0.0], 1.0, 10).is_ok());
        assert!(index.search("ns", &[1.0, 0.0], -1.0, 10).is_ok());

        expect_invalid(index.search("ns", &[1.0, 0.0], 0.0, 0));
        expect_invalid(index.upsert("ns", "a", &[1.0, 0.0], 0));
        expect_invalid(index.upsert("ns", "", &[1.0, 0.0], 60));

        expect_invalid(index.search("", &[1.0, 0.0], 0.0, 10));
        expect_invalid(index.upsert("", "a", &[1.0, 0.0], 60));
        expect_invalid(index.invalidate(""));
    }

    #[test]
    fn replace_updates_vector_and_keeps_single_entry() {
        let index = InMemorySemanticIndex::new();
        upsert_ok(&index, "ns", "a", &[1.0, 0.0]);
        upsert_ok(&index, "ns", "a", &[0.0, 1.0]);

        assert!(
            index
                .search("ns", &[1.0, 0.0], 0.5, 10)
                .expect("search should succeed")
                .is_empty()
        );
        let results = index
            .search("ns", &[0.0, 1.0], 0.5, 10)
            .expect("search should succeed");
        assert_eq!(ids(&results), ["a"]);
        assert_score(results[0].score, 1.0);

        // Still exactly one live entry in the namespace.
        assert_eq!(index.invalidate("ns").expect("invalidate"), 1);
    }

    #[test]
    fn invalidate_removes_only_exact_namespace() {
        let index = InMemorySemanticIndex::new();
        upsert_ok(&index, "ns", "a", &[1.0, 0.0]);
        upsert_ok(&index, "ns", "b", &[0.0, 1.0]);
        upsert_ok(&index, "ns2", "a", &[1.0, 0.0]);

        assert_eq!(index.invalidate("ns").expect("invalidate"), 2);
        assert!(
            index
                .search("ns", &[1.0, 0.0], -1.0, 10)
                .expect("search should succeed")
                .is_empty()
        );

        // Other namespace is untouched.
        let results = index
            .search("ns2", &[1.0, 0.0], 0.0, 10)
            .expect("search should succeed");
        assert_eq!(ids(&results), ["a"]);

        // Second invalidate of the same namespace removes nothing.
        assert_eq!(index.invalidate("ns").expect("invalidate"), 0);
    }

    fn insert_expired(index: &InMemorySemanticIndex, namespace: &str, entry_id: &str) {
        let mut namespaces = index
            .namespaces
            .lock()
            .expect("semantic index mutex poisoned");
        namespaces
            .entry(namespace.to_string())
            .or_default()
            .insert(
                entry_id.to_string(),
                Entry {
                    vector: vec![1.0, 0.0],
                    norm: 1.0,
                    expires_at: Instant::now() - Duration::from_secs(1),
                },
            );
    }

    #[test]
    fn expired_entries_pruned_on_search() {
        let index = InMemorySemanticIndex::new();
        insert_expired(&index, "ns", "old");

        let results = index
            .search("ns", &[1.0, 0.0], -1.0, 10)
            .expect("search should succeed");
        assert!(results.is_empty());
    }

    #[test]
    fn expired_entries_pruned_before_dimension_check_on_upsert() {
        let index = InMemorySemanticIndex::new();
        insert_expired(&index, "ns", "old");

        // The expired dim-2 entry must not block a dim-3 upsert.
        upsert_ok(&index, "ns", "new", &[1.0, 0.0, 0.0]);
        let results = index
            .search("ns", &[1.0, 0.0, 0.0], 0.0, 10)
            .expect("search should succeed");
        assert_eq!(ids(&results), ["new"]);
    }

    #[test]
    fn expired_entries_not_counted_by_invalidate() {
        let index = InMemorySemanticIndex::new();
        insert_expired(&index, "ns", "old");

        assert_eq!(index.invalidate("ns").expect("invalidate"), 0);
    }
}
