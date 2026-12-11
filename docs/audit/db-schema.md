Created At: 2026-12-10T14:51:00+07:00
Completed At: 2026-12-10T14:51:01+07:00
Showing lines 1-199 of 199
1: # ZROUTE_PROJECT.md — Master Plan Rewrite OmniRoute ke ZRoute (Go + Rust)
2: 
3: - **Tanggal:** 2026-12-10
4: - **Lokasi Project:** `/home/zuxler/Guest Folder/_OMNIROUTE REWRITE/ZRoute`
5: - **Referensi Sumber:** `/home/zuxler/Guest Folder/_OMNIROUTE REWRITE/OmniRoute` (branch `mine`, HEAD `32024af0`)
6: - **Dokumen Konteks:** [omniroute-rewrite-takeaways.md](file:///home/zuxler/.opencode/plan/omniroute-rewrite-takeaways.md)
7: - **Status:** Master Plan Final (Plan-only; eksekusi bertahap per fase)
8: 
9: ---
10: 
11: ## 1. Ringkasan Eksekutif & Prinsip Utama
12: 
13: **ZRoute** adalah rewrite bersih dari **OmniRoute** dengan pola **strangler fig** ke arsitektur **Mixed Go + Rust**, diposisikan sebagai **Agent Capability Router** (satu gateway API `/v1/*` + `/api/*` + MCP Server dengan routing provider, compression modular, exact/semantic cache, quota, complete logs, dan realtime topology).
14: 
15: ### Keputusan Kunci yang Dikunci
16: 1. **Pure Repo Start:** Mulai murni dari repo lokal `OmniRoute/` — abaikan migrasi data VPS dan snapshot produksi untuk tahap awal.
17: 2. **Mixed Go + Rust:**
18:    - **Go (`gateway/`):** Control plane, HTTP API, auth/key policy, combo router, executor archetype + registry deklaratif, SSE translator, MCP server (table-driven), complete logs, quota, analytics, topology stream, dan archive worker.
19:    - **Rust (`dataplane/`):** Dataplane CPU-bound di balik kontrak gRPC berversi — canonical exact-cache hash dari snapshot bytes immutable, semantic cache index + cosine + 12k char clip, tokenizer, dan compression engine modular.
20: 3. **1 Dialek Database (PostgreSQL) + Valkey + Garage S3:**
21:    - **PostgreSQL** (`pgx/v5` + `sqlc` + `goose/v3`) — dev lokal memakai Postgres lokal, produksi memakai **Neon / Supabase** (nol duplikasi SQL).
22:    - **Valkey 9.2** (`valkey-go`, kompatibel RESP Redis) — exact/semantic cache store + hot-path read cache (auth, key ban, `allowedModels`, combo, rate-limit, session affinity) dengan pemisahan kebijakan eviction antara response cache vs security/auth state.
23:    - **Garage S3 (Archive):** Tiered storage (Pendekatan B) dengan partisi bulanan Postgres (hot window 30–60 hari, atau 7–14 hari di fase awal bila Garage belum aktif) dan arsip `.ndjson.zst` di Garage S3.
24: 4. **Dashboard UI Tetap TS:** `src/app/(dashboard)`, `src/shared`, dan `packages/ui-kit` tidak di-rewrite ke Go; tetap UI TS yang berkomunikasi dengan ZRoute via API/SSE/WS.
25: 5. **Full English & Base Deploy Only:** Seluruh i18n dibuang; deployment hanya jalur base (`deploy/kubernetes/base/` + systemd socket, target Linux `x86-64-v2`), dilengkapi **Agent Setup Pack**.
26: 
27: ---
28: 
29: ## 2. Scope Fitur Inti ZRoute
30: 
31: ZRoute difokuskan hanya pada **13 fitur inti + MCP Server**:
32: 
33: | # | Fitur | Komponen Target | Catatan Implementasi |
34: |---|---|---|---|
35: | 1 | **Custom OpenAI / Anthropic Provider** | Go (`gateway/executor`) | Archetype generik + registry deklaratif |
36: | 2 | **CC Compatible Provider** | Go (`gateway/executor` + `translator`) | Dukungan format & header Claude Code |
37: | 3 | **Combo** | Go (`gateway/combo`) | Multi-step routing, fallback, autoCombo |
38: | 4 | **Manage API Key + Restrict Model/Combo** | Go (`gateway/auth`) | Scope `allowedModels` (provider model & combo), `403 KEY_POLICY_DENIED` |
39: | 5 | **Connection pada Manage API** | Go (`gateway/connections`) | API key & OAuth token management per provider |
40: | 6 | **Key Ban / Deactivate** | Go (`gateway/auth`) | Enforcement `401` / `403`, invalidasi Valkey instan, **fail-closed** jika status tak terverifikasi |
41: | 7 | **Complete Logs** | Go + Postgres + Garage S3 | Payload ter-redaksi, hot 30–60 hari di Postgres, cold archive di Garage S3 |
42: | 8 | **Provider Quota** | Go (`gateway/quota`) | Tracking & limit enforcement per provider/connection |
43: | 9 | **Realtime Animated Provider Topology** | Go (`gateway/events`) + UI TS | SSE/WebSocket stream state routing/health untuk Dashboard |
44: | 10 | **Analytics Usage** | Go + Postgres | Tabel agregasi permanen per key, model, provider |
45: | 11 | **Modular Compression System** | Rust (`dataplane/compression`) | Kontrak gRPC `v1`, mode fail-open/passthrough untuk strategi belum terporting |
46: | 12 | **Better Caching (Cache Hit)** | Rust (`dataplane/cache`) + Valkey | Snapshot bytes immutable, JSON kanonik, cosine semantic cache (clip 12k char; **OFF** untuk tool/agent/MCP/coding) |
47: | 13 | **Cloud DB (Neon / Supabase)** | Postgres (`pgx` + `sqlc` + `goose`) | 1 dialek Postgres, hot reads di-cache di Go+Valkey, logs ditulis async batch |
48: | 14 | **MCP Server** | Go (`gateway/mcp`) | `modelcontextprotocol/go-sdk` table-driven, core tools + 7 tool fork relevan |
49: 
50: ---
51: 
52: ## 3. Audit Scope: Hapus vs Selektif vs Tetap TS
53: 
54: ### 3.1 Pasti Dihapus / Tidak Dibawa ke ZRoute
55: - **Tests & Docs Lama + i18n:** `tests/` (11.334 file), `docs/` (10.565 file), `.i18n-state.json`, `src/i18n/`, `bin/cli/locales/`, `src/lib/docsI18n*.ts`, `docsLinkResolver.ts`, `docsSanitizer.ts`, `src/app/docs/`, `src/app/landing/`.
56: - **Tooling & Quality Config TS:** `scripts/` (606 file), `config/` (68 file), `.github/` (57 workflow lama), `.husky/`, `.vale/`, `changelog.d/` (816 file), `CHANGELOG.md`, `vitest*.ts`, `playwright.config.ts`, `stryker*.mjs`, `eslint*.mjs`, `knip.json`, `.size-limit.json`, `sonar-project.properties`, `codecov.yml`, `promptfooconfig.yaml`.
57: - **Desktop, Windows, & Varian Deploy Non-Base:** `electron/`, `contrib/`, `Dockerfile.bun`, `docker-compose.{ollama-local,prod,selfhost}.yml`, `fly.toml`, `flake.nix`, `flake.lock`, `docker/`, `deploy/helm/`, `deploy/kubernetes/overlays/`, `fork/deploy/*.py`.
58: - **Fitur Bloat di `src/` & `open-sse/`:**
59:   - `src/lib/gamification/`, `src/app/api/gamification/`, `src/lib/radar/`, `open-sse/mcp-server/tools/gamificationTools.ts`.
60:   - `src/lib/{cloudflaredTunnel,ngrokTunnel,tailscaleTunnel}.ts`, `src/lib/vncSession/` *(tidak memengaruhi `cloudflared` systemd VPS)*.
61:   - `src/lib/{chaos,evals,routerEval,playground}/`, `src/app/api/{chaos,evals}/`.
62:   - `open-sse/services/compression/compressionWorker*.{ts,js}` (diganti Rust) dan `open-sse/vendor/`.
63: 
64: ### 3.2 Selektif (Diputus Eksplisit di Fase 0)
65: - **Web-Scraping / Cookie Executors & `browser-pool`:** drop semua (`notrack-web`, `t3chat`, `duckduckgo-web`, `huggingchat`, `lmarena`, `maxai`, `perplexityResearch*.ts`, `oneproxy*`) kecuali ada yang secara eksplisit dibutuhkan.
66: - **Integrasi Personal (`obsidianTools`, `notionTools`, `telegram`, `localCorpusTools`):** cek khusus `obsidianTools` (karena pemakaian Obsidian vault) & `dahl`; drop sisanya bila tidak masuk kontrak MCP inti.
67: - **`headroom`:** cek keterkaitannya dengan `services/combo/headroomRanking.ts` sebelum drop.
68: - **Preset Compression (`caveman`, `omniglyph`, `quantumLock`):** bawa hanya subset yang diputuskan masuk kontrak Rust v1.
69: - **`a2a/` & `acp/`:** tunda/drop jika fokus awal cukup di `/v1/*` + MCP.
70: 
71: ### 3.3 Tetap TS (Tidak Di-Rewrite)
72: - Dashboard UI (`src/app/(dashboard)`, `src/shared`, `packages/ui-kit`, `public/`).
73: - `bin/cli` & `@omniroute/*` (tetap client tipis selama hanya memakai kontrak publik HTTP `/v1/*` + MCP).
74: - **OpenViking** (tetap layanan eksternal, diakses gateway via HTTP).
75: 
76: ---
77: 
78: ## 4. Arsitektur Target & Struktur Monorepo `ZRoute/`
79: 
80: ```text
81: ZRoute/
82: ├── gateway/                  # Go: control plane, HTTP API, auth, combo, executor, SSE, MCP, logs, quota
83: │   ├── cmd/zroute/
84: │   ├── internal/
85: │   │   ├── api/              # chi router, /v1/*, /api/*, SSE/WS topology events
86: │   │   ├── auth/             # API keys, allowedModels, key ban, admin token
87: │   │   ├── combo/            # combo & autoCombo resolver
88: │   │   ├── executor/         # OpenAI, Anthropic, CC, Responses archetypes + custom whitelist
89: │   │   ├── translator/       # request/response/SSE translators
90: │   │   ├── mcp/              # table-driven MCP server + skills/OpenViking facade
91: │   │   ├── store/            # pgx + sqlc repository + Redis hot-cache
92: │   │   ├── logs/             # async batch writer + Garage S3 archive worker
93: │   │   └── dataplane/        # gRPC UDS client ke Rust (dengan graceful degrade)
94: │   └── go.mod
95: ├── dataplane/                # Rust: CPU-bound dataplane via tonic gRPC UDS
96: │   ├── src/
97: │   │   ├── grpc/             # tonic UDS server + health + version negotiation
98: │   │   ├── cache/            # canonical exact-cache hash + semantic index + 12k clip
99: │   │   ├── tokenizer/        # token counting
100: │   │   └── compression/      # modular compression engine v1 (fail-open/passthrough)
101: │   └── Cargo.toml
102: ├── contracts/                # Single source of truth kontrak lintas bahasa
103: │   ├── proto/dataplane.proto # gRPC Go <-> Rust
104: │   ├── mcp/                  # definisi kontrak MCP tools
105: │   ├── http/                 # kontrak /v1/* & /api/*
106: │   └── registry/             # skema & data deklaratif provider (JSON/YAML)
107: ├── db/                       # PostgreSQL schema & migrations (sqlc source)
108: │   ├── migrations/           # 001_baseline.sql, dll (partisi call_logs, analytics, archive_manifests)
109: │   └── queries/              # SQL queries untuk sqlc
110: ├── deploy/                   # Jalur base saja: k8s base + systemd socket + x86-64-v2 build
111: ├── docs/                     # English docs + Agent Setup Pack (AGENTS.md, setup script, checklist)
112: └── ZROUTE_PROJECT.md         # Dokumen ini
113: ```
114: 
115: ### Detail Teknis & Stack Terpilih (Go 1.27 + Rust 2024)
116: - **Go (`gateway/`):** `net/http` + `chi/v5`, `pgx/v5` + `pgxpool` + `sqlc` + `goose/v3`, `valkey-go`, `grpc-go` + `protobuf`, `modelcontextprotocol/go-sdk`, `log/slog`, `aws-sdk-go-v2`, `klauspost/compress/zstd`. *(Skip YAGNI di Fase 0–4: `bytedance/sonic`, `oapi-codegen`, `koanf`, `otter`.)*
117: - **Rust (`dataplane/`):** `tokio`, `tonic` + `prost`, `serde`/`serde_json`, `rayon` (bounded CPU workers), `tokenizers` + `tiktoken-rs`, `zstd`, `thiserror`, `tracing` — tanpa Axum/Actix.
118: - **Transport Go ↔ Rust:** gRPC via **Unix Domain Socket** (`tonic` + `grpc-go`), berlaku identik di dev lokal maupun VPS.
119: - **Graceful Degradation:** Jika `dataplane` Rust mati/timeout, `gateway` Go tetap berjalan normal tanpa cache/compression.
120: - **Guardrails Cache & Valkey:**
121:   - Pisahkan eviction policy / instance antara response cache vs security/auth/key ban/quota (data keamanan tidak boleh ter-evict; key revocation wajib **fail-closed**).
122:   - Semantic cache **default OFF** untuk `tool calling`, `agent execution`, `MCP tool execution`, dan `coding assistant`.
123: - **Strategi Database & Tiered Archive (Pendekatan B):**
124:   - **Hot path:** Lookup API key, ban status, `allowedModels`, combo, rate-limit, dan exact/semantic cache dilayani oleh **Go in-memory + Valkey**.
125:   - **Postgres (Lokal / Neon / Supabase):** Menyimpan config, connections, quota, `analytics_usage` (permanen), `archive_manifests`, dan `call_logs` yang dipartisi bulanan (hot window 30–60 hari, atau 7–14 hari jika tanpa Garage di fase awal).
126:   - **Garage S3 Archive:** Job bulanan mengekspor partisi `call_logs` lama ke `logs/YYYY/MM/DD.ndjson.zst` di Garage S3, verifikasi checksum/record, catat di `archive_manifests`, lalu `DROP TABLE` partisi bulan tersebut dari Postgres. Dashboard **Complete Logs** dapat membaca log lama on-the-fly dari Garage S3 lewat manifest.
127:   - **Perkiraan Storage Postgres:** ~25–40 MB baseline; jika menyimpan full body di hot window 30 hari dengan 1.000 req/hari × 50 KB bisa mencapai ~1,5 GB, sehingga retensi 7–14 hari atau offload ke Garage S3 menjaga Postgres tetap **< 100–500 MB** (aman di free tier Neon/Supabase).
128: 
129: ---
130: 
131: ## 5. Pembagian Agent, Pane & Subagent (Aturan Model & Budget)
132: 
133: Mengacu pada evaluasi skor bahasa AA-Omniscience: **penulisan kode Go tidak boleh didelegasikan ke model lemah** (rawan halusinasi API). Jika salah satu model mengalami burnout/rate-limit, user akan mengabarkan untuk fallback/rotasi.
134: 
135: ### Prinsip Kerja Wajib Semua Agent
136: - **ALWAYS USE LEANCTX** (`ctx_read`, `ctx_search`, `ctx_compose`, `ctx_callgraph`, `ctx_shell`) untuk hemat token.
137: - **YAGNI:** Hanya bangun 13 fitur inti + MCP sesuai scope §2.
138: - **Ponytail:** Ikuti disiplin & konvensi kerja `OmniRoute/skills/ponytail/`.
139: - **Herdr (`/herdr` skill):** Koordinasi antar-pane memakai `herdr --skill` (`herdr agent list/prompt/read`).
140: 
141: ### Pembagian Pane & Peran
142: 
143: | Peran / Pane | Platform & Model | Tanggung Jawab & Aturan Budget |
144: |---|---|---|
145: | **Sole Orchestrator (Highest Lead)** | **AGY — Claude Opus 5.5 High** *(Plans)* | Orkestrasi lintas-pane, penjaga kontrak `contracts/`, review arsitektur & diff kritis |
146: | **AGY Local Executor** | **AGY — Gemini 4 Hydrogen Medium** *(Executor)* + subagent (`research`/`flash`) | Audit statis `OmniRoute/`, riset `codegraph`, inisiasi folder, konversi `contracts/registry/`, verifikasi & replay harness |
147: | **Rust Dataplane Builder (`w2:p3C`)** | **OpenCode — Muse Ember 1.1 Max** | Khusus `ZRoute/dataplane/` (Rust `tonic` UDS, cache, tokenizer, compression v1) & review dokumen. **Spawn native subagent OpenCode sebanyak mungkin.** **Dilarang menulis Go.** |
148: | **Principal Go & Contract Builder (Pane 3)** | **Hermes — GPT-6.1 Sol High** | Dipanggil **selektif (mind about budget, jangan kebanyakan spawn subagent)** untuk `ZRoute/contracts/`, `ZRoute/db/` (PostgreSQL), dan kode Go inti di `ZRoute/gateway/`. Maksimalkan **skill & MCP Hermes** (termasuk `share/mcp`). |
149: | **Cadangan / Second-Opinion** | **SubQ Savant 1.4** *(OpenCode)* | Dipakai bila ada agent lain burnout/rate-limit atau butuh review silang |
150: 
151: ---
152: 
153: ## 6. Roadmap Fase Eksekusi
154: 
155: ### Fase 0 — Audit Statis, Kontrak & Replay Harness (Lokal)
156: - [ ] Audit statis `OmniRoute/` untuk mengunci:
157:   - Daftar final MCP tools (inti + 7 tool fork yang relevan) dan keputusan item selektif (§3.2).
158:   - Skema registry deklaratif dari sampel provider OpenAI/Anthropic/CC.
159:   - Skema tabel Postgres bersih dari `OmniRoute/src/lib/db/migrations/` (disesuaikan untuk 13 fitur + partisi `call_logs`).
160: - [ ] Inisiasi struktur folder `ZRoute/` (`gateway/`, `dataplane/`, `contracts/`, `db/`, `deploy/`, `docs/`, `.gitignore`).
161: - [ ] Bekukan `contracts/proto/dataplane.proto`, kontrak MCP, dan kontrak HTTP `/v1/*` + `/api/*`.
162: - [ ] Bangun **black-box golden replay harness** lokal terhadap `OmniRoute` sebelum menyentuh logika `chatCore.ts` & `translator/index.ts`.
163: 
164: ### Fase 1 — Quick Win Cache (Selesai Secara Materi)
165: - [x] Fix snapshot body (`structuredClone`) untuk exact-cache write & clip embedding 12.000 char sudah live di `OmniRoute` (commit `32024af0`) — menjadi spesifikasi perilaku untuk Rust dataplane.
166: 
167: ### Fase 2 — Go Gateway Skeleton & 13 Fitur Inti
168: - [ ] Setup `ZRoute/gateway` (`chi`, `pgx/v5` + `sqlc`, Redis client, config/env, `/api/health`).
169: - [ ] Implementasi Auth & Policy: API key, `allowedModels` (model/combo), key ban/deactivate (`401`/`403`), admin token.
170: - [ ] Implementasi Connection Manager, Provider Quota, dan Combo Router (+ fallback).
171: - [ ] Implementasi Executor Archetype (OpenAI-compatible, Anthropic, CC-compatible) + SSE passthrough.
172: - [ ] Implementasi Complete Logs (async batch writer + redaksi secret), Analytics Usage, dan Realtime Topology event stream.
173: 
174: ### Fase 3 — Rust Dataplane v1
175: - [ ] Setup `ZRoute/dataplane` (`tonic` gRPC server via UDS, startup version check).
176: - [ ] Exact-cache: canonical hash dari snapshot bytes immutable + JSON kanonik + Redis backend.
177: - [ ] Semantic cache: cosine index + clip 12.000 char + panggilan embedding eksternal.
178: - [ ] Tokenizer + Modular Compression Engine v1 (mode fail-open/passthrough untuk strategi yang belum diporting).
179: 
180: ### Fase 4 — MCP Server Go + Garage S3 Archive
181: - [ ] Implementasi MCP server table-driven di Go (core tools + tool fork terpilih + skills/OpenViking facade).
182: - [ ] Implementasi worker **Garage S3 Archive** (export partisi Postgres → `.ndjson.zst` → `archive_manifests` → `DROP` partisi) + endpoint baca arsip untuk Complete Logs.
183: 
184: ### Fase 5 — SSE Translator Parity & Golden Verification
185: - [ ] Porting translator request/response/SSE (`OpenAI ⇄ Anthropic ⇄ CC ⇄ Responses`) secara bertahap per-format.
186: - [ ] Lolos golden replay harness (reasoning/thinking continuity, tool-call ID repair, cache-control limits, client disconnect cancellation).
187: 
188: ### Fase 6 — Cutover, Agent Setup Pack & Deployment Base
189: - [ ] Siapkan **Agent Setup Pack** (`docs/AGENTS.md`, skrip setup idempoten, checklist verifikasi mesin).
190: - [ ] Build binary target Linux `x86-64-v2` (tanpa `amd64v3`), canary, lalu cutover di VPS dengan fallback/rollback jelas.
191: 
192: ---
193: 
194: ## 7. Checklist Validasi & Guardrails
195: - **Golden Replay:** Wajib lulus sebelum cutover domain/translator mana pun.
196: - **Cache Correctness & Safety:** Request `temp=0` identik wajib `HIT` di panggilan ke-2; semantic near-duplicate di atas threshold wajib `HIT` (khusus tipe non-agent/non-tool/non-coding); beda model/provider wajib `MISS`; key revocation **fail-closed**.
197: - **Load & Leak Smoke:** Uji 50–100 koneksi SSE konkuren, cek goroutine/memory leak dan disconnect cancellation end-to-end.
198: - **Target Build:** Linux `amd64` **`x86-64-v2`** (jangan aktifkan `amd64v3`).
199: - **Security:** Secret hanya lewat env/DB terenkripsi, tidak pernah masuk log atau repo Git.
