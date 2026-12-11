# ZROUTE_PROJECT.md — Master Plan Rewrite OmniRoute ke ZRoute (Go + Rust)

- **Tanggal:** 2026-12-10
- **Lokasi Project:** `/home/zuxler/Guest Folder/_OMNIROUTE REWRITE/ZRoute`
- **Referensi Sumber:** `/home/zuxler/Guest Folder/_OMNIROUTE REWRITE/OmniRoute` (branch `mine`, HEAD `32024af0`)
- **Dokumen Konteks:** [omniroute-rewrite-takeaways.md](file:///home/zuxler/.opencode/plan/omniroute-rewrite-takeaways.md)
- **Status:** Master Plan Final (Plan-only; eksekusi bertahap per fase)

---

## 1. Ringkasan Eksekutif & Prinsip Utama

**ZRoute** adalah rewrite bersih dari **OmniRoute** dengan pola **strangler fig** ke arsitektur **Mixed Go + Rust**, diposisikan sebagai **Agent Capability Router** (satu gateway API `/v1/*` + `/api/*` + MCP Server dengan routing provider, compression modular, exact/semantic cache, quota, complete logs, dan realtime topology).

### Keputusan Kunci yang Dikunci
1. **Pure Repo Start:** Mulai murni dari repo lokal `OmniRoute/` — abaikan migrasi data VPS dan snapshot produksi untuk tahap awal.
2. **Mixed Go + Rust:**
   - **Go (`gateway/`):** Control plane, HTTP API, auth/key policy, combo router, executor archetype + registry deklaratif, SSE translator, MCP server (table-driven), complete logs, quota, analytics, topology stream, dan archive worker.
   - **Rust (`dataplane/`):** Dataplane CPU-bound di balik kontrak gRPC berversi — canonical exact-cache hash dari snapshot bytes immutable, semantic cache index + cosine + 12k char clip, tokenizer, dan compression engine modular.
3. **1 Dialek Database (PostgreSQL) + Valkey + Garage S3:**
   - **PostgreSQL** (`pgx/v5` + `sqlc` + `goose/v3`) — dev lokal memakai Postgres lokal, produksi memakai **Neon / Supabase** (nol duplikasi SQL).
   - **Valkey 9.2** (`valkey-go`, kompatibel RESP Redis) — exact/semantic cache store + hot-path read cache (auth, key ban, `allowedModels`, combo, rate-limit, session affinity) dengan pemisahan kebijakan eviction antara response cache vs security/auth state.
   - **Garage S3 (Archive):** Tiered storage (Pendekatan B) dengan partisi bulanan Postgres (hot window 30–60 hari, atau 7–14 hari di fase awal bila Garage belum aktif) dan arsip `.ndjson.zst` di Garage S3.
4. **Dashboard UI Tetap TS:** `src/app/(dashboard)`, `src/shared`, dan `packages/ui-kit` tidak di-rewrite ke Go; tetap UI TS yang berkomunikasi dengan ZRoute via API/SSE/WS.
5. **Full English & Base Deploy Only:** Seluruh i18n dibuang; deployment hanya jalur base (`deploy/kubernetes/base/` + systemd socket, target Linux `x86-64-v2`), dilengkapi **Agent Setup Pack**.

---

## 2. Scope Fitur Inti ZRoute

ZRoute difokuskan hanya pada **13 fitur inti + MCP Server**:

| # | Fitur | Komponen Target | Catatan Implementasi |
|---|---|---|---|
| 1 | **Custom OpenAI / Anthropic Provider** | Go (`gateway/executor`) | Archetype generik + registry deklaratif |
| 2 | **CC Compatible Provider** | Go (`gateway/executor` + `translator`) | Dukungan format & header Claude Code |
| 3 | **Combo** | Go (`gateway/combo`) | Multi-step routing, fallback, autoCombo |
| 4 | **Manage API Key + Restrict Model/Combo** | Go (`gateway/auth`) | Scope `allowedModels` (provider model & combo), `403 KEY_POLICY_DENIED` |
| 5 | **Connection pada Manage API** | Go (`gateway/connections`) | API key & OAuth token management per provider |
| 6 | **Key Ban / Deactivate** | Go (`gateway/auth`) | Enforcement `401` / `403`, invalidasi Valkey instan, **fail-closed** jika status tak terverifikasi |
| 7 | **Complete Logs** | Go + Postgres + Garage S3 | Payload ter-redaksi, hot 30–60 hari di Postgres, cold archive di Garage S3 |
| 8 | **Provider Quota** | Go (`gateway/quota`) | Tracking & limit enforcement per provider/connection |
| 9 | **Realtime Animated Provider Topology** | Go (`gateway/events`) + UI TS | SSE/WebSocket stream state routing/health untuk Dashboard |
| 10 | **Analytics Usage** | Go + Postgres | Tabel agregasi permanen per key, model, provider |
| 11 | **Modular Compression System** | Rust (`dataplane/compression`) | Kontrak gRPC `v1`, mode fail-open/passthrough untuk strategi belum terporting |
| 12 | **Better Caching (Cache Hit)** | Rust (`dataplane/cache`) + Valkey | Snapshot bytes immutable, JSON kanonik, cosine semantic cache (clip 12k char; **OFF** untuk tool/agent/MCP/coding) |
| 13 | **Cloud DB (Neon / Supabase)** | Postgres (`pgx` + `sqlc` + `goose`) | 1 dialek Postgres, hot reads di-cache di Go+Valkey, logs ditulis async batch |
| 14 | **MCP Server** | Go (`gateway/mcp`) | `modelcontextprotocol/go-sdk` table-driven, core tools + 7 tool fork relevan |

---

## 3. Audit Scope: Hapus vs Selektif vs Tetap TS

### 3.1 Pasti Dihapus / Tidak Dibawa ke ZRoute
- **Tests & Docs Lama + i18n:** `tests/` (11.334 file), `docs/` (10.565 file), `.i18n-state.json`, `src/i18n/`, `bin/cli/locales/`, `src/lib/docsI18n*.ts`, `docsLinkResolver.ts`, `docsSanitizer.ts`, `src/app/docs/`, `src/app/landing/`.
- **Tooling & Quality Config TS:** `scripts/` (606 file), `config/` (68 file), `.github/` (57 workflow lama), `.husky/`, `.vale/`, `changelog.d/` (816 file), `CHANGELOG.md`, `vitest*.ts`, `playwright.config.ts`, `stryker*.mjs`, `eslint*.mjs`, `knip.json`, `.size-limit.json`, `sonar-project.properties`, `codecov.yml`, `promptfooconfig.yaml`.
- **Desktop, Windows, & Varian Deploy Non-Base:** `electron/`, `contrib/`, `Dockerfile.bun`, `docker-compose.{ollama-local,prod,selfhost}.yml`, `fly.toml`, `flake.nix`, `flake.lock`, `docker/`, `deploy/helm/`, `deploy/kubernetes/overlays/`, `fork/deploy/*.py`.
- **Fitur Bloat di `src/` & `open-sse/`:**
  - `src/lib/gamification/`, `src/app/api/gamification/`, `src/lib/radar/`, `open-sse/mcp-server/tools/gamificationTools.ts`.
  - `src/lib/{cloudflaredTunnel,ngrokTunnel,tailscaleTunnel}.ts`, `src/lib/vncSession/` *(tidak memengaruhi `cloudflared` systemd VPS)*.
  - `src/lib/{chaos,evals,routerEval,playground}/`, `src/app/api/{chaos,evals}/`.
  - `open-sse/services/compression/compressionWorker*.{ts,js}` (diganti Rust) dan `open-sse/vendor/`.

### 3.2 Selektif (Diputus Eksplisit di Fase 0)
- **Web-Scraping / Cookie Executors & `browser-pool`:** drop semua (`notrack-web`, `t3chat`, `duckduckgo-web`, `huggingchat`, `lmarena`, `maxai`, `perplexityResearch*.ts`, `oneproxy*`) kecuali ada yang secara eksplisit dibutuhkan.
- **Integrasi Personal (`obsidianTools`, `notionTools`, `telegram`, `localCorpusTools`):** cek khusus `obsidianTools` (karena pemakaian Obsidian vault) & `dahl`; drop sisanya bila tidak masuk kontrak MCP inti.
- **`headroom`:** cek keterkaitannya dengan `services/combo/headroomRanking.ts` sebelum drop.
- **Preset Compression (`caveman`, `omniglyph`, `quantumLock`):** bawa hanya subset yang diputuskan masuk kontrak Rust v1.
- **`a2a/` & `acp/`:** tunda/drop jika fokus awal cukup di `/v1/*` + MCP.

### 3.3 Tetap TS (Tidak Di-Rewrite)
- Dashboard UI (`src/app/(dashboard)`, `src/shared`, `packages/ui-kit`, `public/`).
- `bin/cli` & `@omniroute/*` (tetap client tipis selama hanya memakai kontrak publik HTTP `/v1/*` + MCP).
- **OpenViking** (tetap layanan eksternal, diakses gateway via HTTP).

---

## 4. Arsitektur Target & Struktur Monorepo `ZRoute/`

```text
ZRoute/
├── gateway/                  # Go: control plane, HTTP API, auth, combo, executor, SSE, MCP, logs, quota
│   ├── cmd/zroute/
│   ├── internal/
│   │   ├── api/              # chi router, /v1/*, /api/*, SSE/WS topology events
│   │   ├── auth/             # API keys, allowedModels, key ban, admin token
│   │   ├── combo/            # combo & autoCombo resolver
│   │   ├── executor/         # OpenAI, Anthropic, CC, Responses archetypes + custom whitelist
│   │   ├── translator/       # request/response/SSE translators
│   │   ├── mcp/              # table-driven MCP server + skills/OpenViking facade
│   │   ├── store/            # pgx + sqlc repository + Redis hot-cache
│   │   ├── logs/             # async batch writer + Garage S3 archive worker
│   │   └── dataplane/        # gRPC UDS client ke Rust (dengan graceful degrade)
│   └── go.mod
├── dataplane/                # Rust: CPU-bound dataplane via tonic gRPC UDS
│   ├── src/
│   │   ├── grpc/             # tonic UDS server + health + version negotiation
│   │   ├── cache/            # canonical exact-cache hash + semantic index + 12k clip
│   │   ├── tokenizer/        # token counting
│   │   └── compression/      # modular compression engine v1 (fail-open/passthrough)
│   └── Cargo.toml
├── contracts/                # Single source of truth kontrak lintas bahasa
│   ├── proto/dataplane.proto # gRPC Go <-> Rust
│   ├── mcp/                  # definisi kontrak MCP tools
│   ├── http/                 # kontrak /v1/* & /api/*
│   └── registry/             # skema & data deklaratif provider (JSON/YAML)
├── db/                       # PostgreSQL schema & migrations (sqlc source)
│   ├── migrations/           # 001_baseline.sql, dll (partisi call_logs, analytics, archive_manifests)
│   └── queries/              # SQL queries untuk sqlc
├── deploy/                   # Jalur base saja: k8s base + systemd socket + x86-64-v2 build
├── docs/                     # English docs + Agent Setup Pack (AGENTS.md, setup script, checklist)
└── ZROUTE_PROJECT.md         # Dokumen ini
```

### Detail Teknis & Stack Terpilih (Go 1.27 + Rust 2024)
- **Go (`gateway/`):** `net/http` + `chi/v5`, `pgx/v5` + `pgxpool` + `sqlc` + `goose/v3`, `valkey-go`, `grpc-go` + `protobuf`, `modelcontextprotocol/go-sdk`, `log/slog`, `aws-sdk-go-v2`, `klauspost/compress/zstd`. *(Skip YAGNI di Fase 0–4: `bytedance/sonic`, `oapi-codegen`, `koanf`, `otter`.)*
- **Rust (`dataplane/`):** `tokio`, `tonic` + `prost`, `serde`/`serde_json`, `rayon` (bounded CPU workers), `tokenizers` + `tiktoken-rs`, `zstd`, `thiserror`, `tracing` — tanpa Axum/Actix.
- **Transport Go ↔ Rust:** gRPC via **Unix Domain Socket** (`tonic` + `grpc-go`), berlaku identik di dev lokal maupun VPS.
- **Graceful Degradation:** Jika `dataplane` Rust mati/timeout, `gateway` Go tetap berjalan normal tanpa cache/compression.
- **Guardrails Cache & Valkey:**
  - Pisahkan eviction policy / instance antara response cache vs security/auth/key ban/quota (data keamanan tidak boleh ter-evict; key revocation wajib **fail-closed**).
  - Semantic cache **default OFF** untuk `tool calling`, `agent execution`, `MCP tool execution`, dan `coding assistant`.
- **Strategi Database & Tiered Archive (Pendekatan B):**
  - **Hot path:** Lookup API key, ban status, `allowedModels`, combo, rate-limit, dan exact/semantic cache dilayani oleh **Go in-memory + Valkey**.
  - **Postgres (Lokal / Neon / Supabase):** Menyimpan config, connections, quota, `analytics_usage` (permanen), `archive_manifests`, dan `call_logs` yang dipartisi bulanan (hot window 30–60 hari, atau 7–14 hari jika tanpa Garage di fase awal).
  - **Garage S3 Archive:** Job bulanan mengekspor partisi `call_logs` lama ke `logs/YYYY/MM/DD.ndjson.zst` di Garage S3, verifikasi checksum/record, catat di `archive_manifests`, lalu `DROP TABLE` partisi bulan tersebut dari Postgres. Dashboard **Complete Logs** dapat membaca log lama on-the-fly dari Garage S3 lewat manifest.
  - **Perkiraan Storage Postgres:** ~25–40 MB baseline; jika menyimpan full body di hot window 30 hari dengan 1.000 req/hari × 50 KB bisa mencapai ~1,5 GB, sehingga retensi 7–14 hari atau offload ke Garage S3 menjaga Postgres tetap **< 100–500 MB** (aman di free tier Neon/Supabase).

---

## 5. Pembagian Agent, Pane & Subagent (Aturan Model & Budget)

Mengacu pada evaluasi skor bahasa AA-Omniscience: **penulisan kode Go tidak boleh didelegasikan ke model lemah** (rawan halusinasi API). Jika salah satu model mengalami burnout/rate-limit, user akan mengabarkan untuk fallback/rotasi.

### Prinsip Kerja Wajib Semua Agent
- **ALWAYS USE LEANCTX** (`ctx_read`, `ctx_search`, `ctx_compose`, `ctx_callgraph`, `ctx_shell`) untuk hemat token.
- **YAGNI:** Hanya bangun 13 fitur inti + MCP sesuai scope §2.
- **Ponytail:** Ikuti disiplin & konvensi kerja `OmniRoute/skills/ponytail/`.
- **Herdr (`/herdr` skill):** Koordinasi antar-pane memakai `herdr --skill` (`herdr agent list/prompt/read`).

### Pembagian Pane & Peran

| Peran / Pane | Platform & Model | Tanggung Jawab & Aturan Budget |
|---|---|---|
| **Sole Orchestrator (Highest Lead)** | **AGY — Claude Opus 5.5 High** *(Plans)* | Orkestrasi lintas-pane, penjaga kontrak `contracts/`, review arsitektur & diff kritis |
| **AGY Local Executor** | **AGY — Gemini 4 Hydrogen Medium** *(Executor)* + subagent (`research`/`flash`) | Audit statis `OmniRoute/`, riset `codegraph`, inisiasi folder, konversi `contracts/registry/`, verifikasi & replay harness |
| **Rust Dataplane Builder (`w2:p3C`)** | **OpenCode — Muse Ember 1.1 Max** | Khusus `ZRoute/dataplane/` (Rust `tonic` UDS, cache, tokenizer, compression v1) & review dokumen. **Spawn native subagent OpenCode sebanyak mungkin.** **Dilarang menulis Go.** |
| **Principal Go & Contract Builder (Pane 3)** | **Hermes — GPT-6.1 Sol High** | Dipanggil **selektif (mind about budget, jangan kebanyakan spawn subagent)** untuk `ZRoute/contracts/`, `ZRoute/db/` (PostgreSQL), dan kode Go inti di `ZRoute/gateway/`. Maksimalkan **skill & MCP Hermes** (termasuk `share/mcp`). |
| **Cadangan / Second-Opinion** | **SubQ Savant 1.4** *(OpenCode)* | Dipakai bila ada agent lain burnout/rate-limit atau butuh review silang |

---

## 6. Roadmap Fase Eksekusi

### Fase 0 — Audit Statis, Kontrak & Replay Harness (Lokal)
- [ ] Audit statis `OmniRoute/` untuk mengunci:
  - Daftar final MCP tools (inti + 7 tool fork yang relevan) dan keputusan item selektif (§3.2).
  - Skema registry deklaratif dari sampel provider OpenAI/Anthropic/CC.
  - Skema tabel Postgres bersih dari `OmniRoute/src/lib/db/migrations/` (disesuaikan untuk 13 fitur + partisi `call_logs`).
- [ ] Inisiasi struktur folder `ZRoute/` (`gateway/`, `dataplane/`, `contracts/`, `db/`, `deploy/`, `docs/`, `.gitignore`).
- [ ] Bekukan `contracts/proto/dataplane.proto`, kontrak MCP, dan kontrak HTTP `/v1/*` + `/api/*`.
- [ ] Bangun **black-box golden replay harness** lokal terhadap `OmniRoute` sebelum menyentuh logika `chatCore.ts` & `translator/index.ts`.

### Fase 1 — Quick Win Cache (Selesai Secara Materi)
- [x] Fix snapshot body (`structuredClone`) untuk exact-cache write & clip embedding 12.000 char sudah live di `OmniRoute` (commit `32024af0`) — menjadi spesifikasi perilaku untuk Rust dataplane.

### Fase 2 — Go Gateway Skeleton & 13 Fitur Inti
- [ ] Setup `ZRoute/gateway` (`chi`, `pgx/v5` + `sqlc`, Redis client, config/env, `/api/health`).
- [ ] Implementasi Auth & Policy: API key, `allowedModels` (model/combo), key ban/deactivate (`401`/`403`), admin token.
- [ ] Implementasi Connection Manager, Provider Quota, dan Combo Router (+ fallback).
- [ ] Implementasi Executor Archetype (OpenAI-compatible, Anthropic, CC-compatible) + SSE passthrough.
- [ ] Implementasi Complete Logs (async batch writer + redaksi secret), Analytics Usage, dan Realtime Topology event stream.

### Fase 3 — Rust Dataplane v1
- [ ] Setup `ZRoute/dataplane` (`tonic` gRPC server via UDS, startup version check).
- [ ] Exact-cache: canonical hash dari snapshot bytes immutable + JSON kanonik + Redis backend.
- [ ] Semantic cache: cosine index + clip 12.000 char + panggilan embedding eksternal.
- [ ] Tokenizer + Modular Compression Engine v1 (mode fail-open/passthrough untuk strategi yang belum diporting).

### Fase 4 — MCP Server Go + Garage S3 Archive
- [ ] Implementasi MCP server table-driven di Go (core tools + tool fork terpilih + skills/OpenViking facade).
- [ ] Implementasi worker **Garage S3 Archive** (export partisi Postgres → `.ndjson.zst` → `archive_manifests` → `DROP` partisi) + endpoint baca arsip untuk Complete Logs.

### Fase 5 — SSE Translator Parity & Golden Verification
- [ ] Porting translator request/response/SSE (`OpenAI ⇄ Anthropic ⇄ CC ⇄ Responses`) secara bertahap per-format.
- [ ] Lolos golden replay harness (reasoning/thinking continuity, tool-call ID repair, cache-control limits, client disconnect cancellation).

### Fase 6 — Cutover, Agent Setup Pack & Deployment Base
- [ ] Siapkan **Agent Setup Pack** (`docs/AGENTS.md`, skrip setup idempoten, checklist verifikasi mesin).
- [ ] Build binary target Linux `x86-64-v2` (tanpa `amd64v3`), canary, lalu cutover di VPS dengan fallback/rollback jelas.

---

## 7. Checklist Validasi & Guardrails
- **Golden Replay:** Wajib lulus sebelum cutover domain/translator mana pun.
- **Cache Correctness & Safety:** Request `temp=0` identik wajib `HIT` di panggilan ke-2; semantic near-duplicate di atas threshold wajib `HIT` (khusus tipe non-agent/non-tool/non-coding); beda model/provider wajib `MISS`; key revocation **fail-closed**.
- **Load & Leak Smoke:** Uji 50–100 koneksi SSE konkuren, cek goroutine/memory leak dan disconnect cancellation end-to-end.
- **Target Build:** Linux `amd64` **`x86-64-v2`** (jangan aktifkan `amd64v3`).
- **Security:** Secret hanya lewat env/DB terenkripsi, tidak pernah masuk log atau repo Git.
