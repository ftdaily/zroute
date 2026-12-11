# Authentication and invalidation

M1-M3 supports one administrator-owned deployment. The configured admin token
is an explicit grant for the implemented key/provider/quota management routes;
inference keys never inherit management permissions. No multi-tenant credential
issuance or inference executor is advertised. Future routing must call `Allowed`
for each resolved model and fallback before dispatch, not just the requested name.

Only SHA-256 API-key digests and display prefixes persist. Plaintext is returned
once on create, with no-store. Admin comparison hashes both tokens then uses a
constant-time comparison. Only native Anthropic ingress accepts x-api-key.

Valkey-State stores key policy for five seconds, without client-side tracking.
Every cache hit is fenced by an authoritative PostgreSQL revision read. A stale
revision reloads PostgreSQL; missing/deleted rows cannot authorize. No Go auth
cache exists. This intentionally favors immediate revocation over avoiding a
PostgreSQL round trip. If State fails, PostgreSQL handles the lookup. If the
authority cannot verify current state, authorization fails closed with 503.

Mutations commit PostgreSQL first, then DEL the hash entry and PUBLISH a safe
invalidation digest. Success is returned only after configured invalidation
succeeds. If invalidation fails, return 503 although the authoritative mutation
may already be committed; revision fencing still prevents stale authorization.
No running subscriber is required for correctness. Disabled State uses only
PostgreSQL. There is no stale-positive fallback when PostgreSQL is unavailable.

Ban/deactivation use PATCH status=banned/deactivated. Revocation uses DELETE;
there are no uncontracted /ban or /revoke routes or unsupported SQL statuses.
No credentials, request bodies or raw backend errors are logged. Tests use fake
credentials and isolated local mocks, never upstream provider traffic.
