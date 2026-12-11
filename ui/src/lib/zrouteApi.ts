export interface ApiKeyItem {
  id: string;
  name: string;
  keyPrefix?: string;
  status: "active" | "deactivated" | "banned";
  statusReason?: string;
  allowedModels: string[];
  scopes: string[];
  expiresAt?: string | null;
  revision: number;
  createdAt: string;
}

export interface ApiKeyIssued {
  key: ApiKeyItem;
  secret: string;
}

export interface ProviderItem {
  id: string;
  providerId: string;
  name: string;
  authType: "api_key" | "oauth";
  status: string;
  priority: number;
  baseUrl?: string;
  targetFormat?: string;
  oauthExpiresAt?: string | null;
  createdAt: string;
  updatedAt: string;
}

export interface ComboStep {
  provider: string;
  model: string;
}

export interface ComboItem {
  id: string;
  name: string;
  strategy?: string;
  steps: ComboStep[];
  createdAt?: string;
}

export interface CallLogItem {
  id: string;
  requestId: string;
  apiKeyId?: string;
  modelRequested: string;
  modelResolved?: string;
  providerId?: string;
  connectionId?: string;
  comboId?: string;
  statusCode?: number;
  latencyMs?: number;
  tokensIn?: number;
  tokensOut?: number;
  tokensCached?: number;
  compressionOutcome?: string;
  cacheStatus?: string;
  source?: string;
  createdAt: string;
  requestBody?: unknown;
  responseBody?: unknown;
  requestHeaders?: Record<string, string[]>;
  responseHeaders?: Record<string, string[]>;
}

export interface AnalyticsRow {
  day: string;
  apiKeyId?: string;
  providerId?: string;
  model?: string;
  requests: number;
  errors: number;
  tokensIn: number;
  tokensOut: number;
  tokensCached: number;
  avgLatencyMs?: number;
}

export interface QuotaEntry {
  connectionId: string;
  providerId: string;
  window: string;
  remaining?: number;
  limit?: number;
  resetAt?: string;
  updatedAt?: string;
}

export interface MCPToolDef {
  name: string;
  description?: string;
  inputSchema?: Record<string, unknown>;
}

const ADMIN_KEY = "zroute_admin_token";
const INF_KEY = "zroute_inference_key";

export function getAdminToken(): string {
  if (typeof window === "undefined") return "";
  return window.sessionStorage.getItem(ADMIN_KEY) || "";
}

export function setAdminToken(token: string): void {
  if (typeof window === "undefined") return;
  if (token) window.sessionStorage.setItem(ADMIN_KEY, token.trim());
  else window.sessionStorage.removeItem(ADMIN_KEY);
}

export function getInferenceKey(): string {
  if (typeof window === "undefined") return "";
  return window.sessionStorage.getItem(INF_KEY) || "";
}

export function setInferenceKey(key: string): void {
  if (typeof window === "undefined") return;
  if (key) window.sessionStorage.setItem(INF_KEY, key.trim());
  else window.sessionStorage.removeItem(INF_KEY);
}

export function clearSessionAuth(): void {
  setAdminToken("");
  setInferenceKey("");
}

async function apiFetch<T>(
  path: string,
  init: RequestInit = {},
  tokenKind: "admin" | "inference" | "none" = "admin"
): Promise<T> {
  const headers = new Headers(init.headers || {});
  if (init.body && !headers.has("Content-Type")) {
    headers.set("Content-Type", "application/json");
  }
  const token =
    tokenKind === "admin"
      ? getAdminToken()
      : tokenKind === "inference"
      ? getInferenceKey()
      : "";
  if (token) {
    headers.set("Authorization", `Bearer ${token}`);
  }
  const res = await fetch(path, { ...init, headers });
  const text = await res.text();
  let parsed: unknown = null;
  if (text) {
    try {
      parsed = JSON.parse(text);
    } catch {
      parsed = text;
    }
  }
  if (!res.ok) {
    const errMsg =
      typeof parsed === "object" && parsed && "error" in parsed
        ? (parsed as { error?: { message?: string; code?: string } }).error?.message ||
          (parsed as { error?: { code?: string } }).error?.code ||
          `HTTP ${res.status}`
        : `HTTP ${res.status}`;
    throw new Error(errMsg);
  }
  return parsed as T;
}

function unwrapList<T>(res: unknown, altKey?: string): T[] {
  if (Array.isArray(res)) return res as T[];
  if (res && typeof res === "object") {
    const obj = res as Record<string, unknown>;
    if (Array.isArray(obj.items)) return obj.items as T[];
    if (altKey && Array.isArray(obj[altKey])) return obj[altKey] as T[];
  }
  return [];
}

export const ALL_44_MCP_SCOPES = [
  "execute:completions",
  "read:cache",
  "read:combos",
  "read:compression",
  "read:health",
  "read:logs",
  "read:models",
  "read:obsidian",
  "read:providers",
  "read:quota",
  "read:recovery",
  "read:skills",
  "read:tools",
  "write:cache",
  "write:combos",
  "write:compression",
];

export const zrouteApi = {
  // Health (no auth)
  health: () => apiFetch<{ status: string; version: string }>("/api/health", {}, "none"),

  // Validate login credentials
  validateAdminToken: async (token: string): Promise<void> => {
    const res = await fetch("/api/keys?limit=1", {
      headers: { Authorization: `Bearer ${token.trim()}` },
    });
    if (!res.ok) {
      throw new Error(`Admin token rejected (HTTP ${res.status})`);
    }
  },
  validateInferenceKey: async (key: string): Promise<void> => {
    const res = await fetch("/v1/models", {
      headers: { Authorization: `Bearer ${key.trim()}` },
    });
    if (!res.ok) {
      throw new Error(`Inference key rejected (HTTP ${res.status})`);
    }
  },

  // API Keys
  listKeys: async (): Promise<ApiKeyItem[]> =>
    unwrapList<ApiKeyItem>(await apiFetch("/api/keys"), "keys"),
  createKey: (body: {
    name: string;
    allowedModels?: string[];
    scopes?: string[];
  }): Promise<ApiKeyIssued> =>
    apiFetch("/api/keys", { method: "POST", body: JSON.stringify(body) }),
  patchKey: (
    id: string,
    body: { status?: string; statusReason?: string; allowedModels?: string[]; scopes?: string[] }
  ): Promise<ApiKeyItem> =>
    apiFetch(`/api/keys/${encodeURIComponent(id)}`, {
      method: "PATCH",
      body: JSON.stringify(body),
    }),
  deleteKey: (id: string): Promise<void> =>
    apiFetch(`/api/keys/${encodeURIComponent(id)}`, { method: "DELETE" }),

  // Providers
  listProviders: async (): Promise<ProviderItem[]> =>
    unwrapList<ProviderItem>(await apiFetch("/api/providers"), "connections"),
  createProvider: (body: {
    providerId: string;
    name: string;
    authType: "api_key" | "oauth";
    credentials: { apiKey?: string; accessToken?: string; refreshToken?: string };
    priority?: number;
  }): Promise<ProviderItem> =>
    apiFetch("/api/providers", { method: "POST", body: JSON.stringify(body) }),
  patchProvider: (
    id: string,
    body: { name?: string; status?: string; priority?: number }
  ): Promise<ProviderItem> =>
    apiFetch(`/api/providers/${encodeURIComponent(id)}`, {
      method: "PATCH",
      body: JSON.stringify(body),
    }),
  deleteProvider: (id: string): Promise<void> =>
    apiFetch(`/api/providers/${encodeURIComponent(id)}`, { method: "DELETE" }),

  // Combos
  listCombos: async (): Promise<ComboItem[]> =>
    unwrapList<ComboItem>(await apiFetch("/api/combos"), "combos"),
  createCombo: (body: { name: string; strategy?: string; steps: ComboStep[] }): Promise<ComboItem> =>
    apiFetch("/api/combos", { method: "POST", body: JSON.stringify(body) }),
  deleteCombo: (id: string): Promise<void> =>
    apiFetch(`/api/combos/${encodeURIComponent(id)}`, { method: "DELETE" }),

  // Quota
  getQuota: async (): Promise<QuotaEntry[]> => {
    const res = await apiFetch<{ quotas?: QuotaEntry[] } | QuotaEntry[]>("/api/usage/quota");
    if (Array.isArray(res)) return res;
    return res.quotas || [];
  },

  // Logs & Analytics
  listCallLogs: async (source: "hot" | "archive" = "hot", limit = 50): Promise<CallLogItem[]> =>
    unwrapList<CallLogItem>(
      await apiFetch(`/api/usage/call-logs?source=${source}&limit=${limit}`),
      "rows"
    ),
  getCallLog: (id: string, source: "hot" | "archive" = "hot"): Promise<CallLogItem> =>
    apiFetch(`/api/usage/call-logs/${encodeURIComponent(id)}?source=${source}`),
  listAnalytics: async (): Promise<AnalyticsRow[]> =>
    unwrapList<AnalyticsRow>(await apiFetch("/api/usage/analytics"), "items"),

  // Models
  listModels: async (): Promise<Array<{ id: string; owned_by?: string }>> => {
    const res = await apiFetch<{ data?: Array<{ id: string; owned_by?: string }> }>(
      "/v1/models",
      {},
      "inference"
    );
    return res.data || [];
  },

  // MCP Streamable HTTP bridge (also used by Compression & Cache pages)
  mcpStatus: () =>
    apiFetch<{
      enabled: boolean;
      contractVersion: string;
      visibleToolCount: number;
      transports: string[];
    }>("/api/mcp/status", {}, "inference"),

  mcpInitialize: async (): Promise<string> => {
    const token = getInferenceKey();
    if (!token) throw new Error("Set an Inference API Key in the top bar (or /login) first.");
    const res = await fetch("/api/mcp/stream", {
      method: "POST",
      headers: {
        Authorization: `Bearer ${token}`,
        Accept: "application/json, text/event-stream",
        "Content-Type": "application/json",
      },
      body: JSON.stringify({
        jsonrpc: "2.0",
        id: 1,
        method: "initialize",
        params: {
          protocolVersion: "2025-03-26",
          capabilities: {},
          clientInfo: { name: "zroute-ui", version: "0.1.1" },
        },
      }),
    });
    if (!res.ok) throw new Error(`MCP initialize failed (HTTP ${res.status})`);
    const sid = res.headers.get("Mcp-Session-Id") || res.headers.get("mcp-session-id");
    if (!sid) throw new Error("Missing Mcp-Session-Id header");
    await fetch("/api/mcp/stream", {
      method: "POST",
      headers: {
        Authorization: `Bearer ${token}`,
        Accept: "application/json, text/event-stream",
        "Content-Type": "application/json",
        "Mcp-Session-Id": sid,
      },
      body: JSON.stringify({ jsonrpc: "2.0", method: "notifications/initialized" }),
    });
    return sid;
  },

  mcpRpc: async <T>(sid: string, method: string, params: Record<string, unknown> = {}): Promise<T> => {
    const token = getInferenceKey();
    const res = await fetch("/api/mcp/stream", {
      method: "POST",
      headers: {
        Authorization: `Bearer ${token}`,
        Accept: "application/json, text/event-stream",
        "Content-Type": "application/json",
        "Mcp-Session-Id": sid,
      },
      body: JSON.stringify({ jsonrpc: "2.0", id: Date.now(), method, params }),
    });
    const text = await res.text();
    let payloadText = text;
    if (text.includes("data: ")) {
      const line = text.split("\n").find((l) => l.startsWith("data: "));
      if (line) payloadText = line.slice(6);
    }
    const parsed = JSON.parse(payloadText) as { result?: T; error?: { message?: string } };
    if (parsed.error) throw new Error(parsed.error.message || "MCP RPC error");
    return parsed.result as T;
  },

  mcpListTools: async (): Promise<{ sid: string; tools: MCPToolDef[] }> => {
    const sid = await zrouteApi.mcpInitialize();
    const res = await zrouteApi.mcpRpc<{ tools?: MCPToolDef[] }>(sid, "tools/list", {});
    return { sid, tools: res.tools || [] };
  },

  mcpCallTool: async (
    name: string,
    args: Record<string, unknown> = {},
    existingSid?: string
  ): Promise<unknown> => {
    const sid = existingSid || (await zrouteApi.mcpInitialize());
    const res = await zrouteApi.mcpRpc<{
      isError?: boolean;
      structuredContent?: unknown;
      content?: Array<{ text?: string }>;
    }>(sid, "tools/call", { name, arguments: args });
    if (res.structuredContent !== undefined) return res.structuredContent;
    if (res.content?.[0]?.text) {
      try {
        return JSON.parse(res.content[0].text);
      } catch {
        return res.content[0].text;
      }
    }
    return res;
  },

  // Playground inference
  invokeInference: async (params: {
    endpoint: "/v1/chat/completions" | "/v1/messages" | "/v1/responses";
    body: Record<string, unknown>;
    engine?: string;
    profile?: string;
    sessionId?: string;
  }): Promise<{
    status: number;
    outcome: string;
    recoveryRef: string;
    body: unknown;
  }> => {
    const token = getInferenceKey();
    if (!token) throw new Error("Set an Inference API Key in the top bar (or /login) first.");
    const headers: Record<string, string> = {
      Authorization: `Bearer ${token}`,
      "Content-Type": "application/json",
    };
    if (params.engine && params.engine !== "default") {
      headers["X-ZRoute-Compression-Engine"] = params.engine;
    }
    if (params.profile && params.profile !== "default") {
      headers["X-ZRoute-Compression-Profile"] = params.profile;
    }
    if (params.sessionId) {
      headers["X-ZRoute-Session-Id"] = params.sessionId;
    }
    const res = await fetch(params.endpoint, {
      method: "POST",
      headers,
      body: JSON.stringify(params.body),
    });
    const text = await res.text();
    let parsed: unknown = text;
    try {
      parsed = JSON.parse(text);
    } catch {
      // keep raw text
    }
    return {
      status: res.status,
      outcome: res.headers.get("X-ZRoute-Compression-Outcome") || "",
      recoveryRef: res.headers.get("X-ZRoute-Recovery-Ref") || "",
      body: parsed,
    };
  },
};
