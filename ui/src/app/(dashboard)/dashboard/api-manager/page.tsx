"use client";

import React, { useEffect, useState } from "react";
import {
  Badge,
  Button,
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
  Input,
  Label,
} from "@omniroute/ui-kit";
import { ALL_44_MCP_SCOPES, ApiKeyItem, zrouteApi } from "@/lib/zrouteApi";

export default function ApiManagerPage() {
  const [keys, setKeys] = useState<ApiKeyItem[]>([]);
  const [name, setName] = useState("");
  const [modelsText, setModelsText] = useState("");
  const [scopesText, setScopesText] = useState("");
  const [issuedSecret, setIssuedSecret] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);

  async function refresh() {
    try {
      setKeys(await zrouteApi.listKeys());
      setError("");
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to load API keys");
    }
  }

  useEffect(() => {
    refresh();
  }, []);

  async function onCreate(e: React.FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    setIssuedSecret("");
    try {
      const allowedModels = modelsText
        .split(",")
        .map((s) => s.trim())
        .filter(Boolean);
      const scopes = scopesText
        .split(",")
        .map((s) => s.trim())
        .filter(Boolean);
      const res = await zrouteApi.createKey({ name: name.trim(), allowedModels, scopes });
      setIssuedSecret(res.secret);
      setName("");
      await refresh();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Create failed");
    } finally {
      setBusy(false);
    }
  }

  async function updateStatus(k: ApiKeyItem, status: "active" | "deactivated" | "banned") {
    try {
      await zrouteApi.patchKey(k.id, { status, statusReason: `updated via UI (${status})` });
      await refresh();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Update failed");
    }
  }

  async function onDelete(id: string) {
    try {
      await zrouteApi.deleteKey(id);
      await refresh();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Delete failed");
    }
  }

  return (
    <div className="space-y-6">
      {error && (
        <div className="p-3 rounded-md border border-red-500/40 bg-red-500/10 text-sm text-red-300">
          {error}
        </div>
      )}

      {issuedSecret && (
        <div className="p-4 rounded-md border border-emerald-500/40 bg-emerald-500/10 space-y-1">
          <div className="text-sm font-medium text-emerald-300">
            API Key Issued (shown once — copy now):
          </div>
          <code className="block text-xs break-all bg-black/40 p-2 rounded">{issuedSecret}</code>
        </div>
      )}

      <Card>
        <CardHeader>
          <CardTitle>Create API Key</CardTitle>
          <CardDescription>
            Scope models/combos and fail-closed MCP scopes. Empty allowedModels allows all active models.
          </CardDescription>
        </CardHeader>
        <CardContent>
          <form onSubmit={onCreate} className="space-y-3">
            <div className="grid grid-cols-1 md:grid-cols-2 gap-3">
              <div className="space-y-1">
                <Label>Key Name</Label>
                <Input
                  required
                  placeholder="local-agent-key"
                  value={name}
                  onChange={(e) => setName(e.target.value)}
                />
              </div>
              <div className="space-y-1">
                <Label>Allowed Models / Combos (comma-separated)</Label>
                <Input
                  placeholder="openai/gpt-4o, anthropic/claude-sonnet-4-6"
                  value={modelsText}
                  onChange={(e) => setModelsText(e.target.value)}
                />
              </div>
            </div>
            <div className="space-y-1">
              <div className="flex items-center justify-between">
                <Label>MCP Scopes (comma-separated)</Label>
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  onClick={() => setScopesText(ALL_44_MCP_SCOPES.join(", "))}
                >
                  Grant All 44 MCP Scopes
                </Button>
              </div>
              <Input
                placeholder="execute:completions, read:health, ..."
                value={scopesText}
                onChange={(e) => setScopesText(e.target.value)}
              />
            </div>
            <Button type="submit" disabled={busy}>
              {busy ? "Creating..." : "Create Key"}
            </Button>
          </form>
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle>Issued Keys ({keys.length})</CardTitle>
        </CardHeader>
        <CardContent className="space-y-2">
          {keys.map((k) => (
            <div
              key={k.id}
              className="flex flex-wrap items-center justify-between gap-3 p-3 rounded-md border border-[var(--ci-border)]"
            >
              <div>
                <div className="font-medium text-sm">
                  {k.name}{" "}
                  <span className="text-xs text-[var(--ci-fg-muted)]">({k.keyPrefix || k.id})</span>
                </div>
                <div className="text-xs text-[var(--ci-fg-muted)]">
                  Models: {k.allowedModels?.length ? k.allowedModels.join(", ") : "all"} · Scopes:{" "}
                  {k.scopes?.length || 0}
                </div>
              </div>
              <div className="flex items-center gap-2">
                <Badge
                  tone={
                    k.status === "active"
                      ? "success"
                      : k.status === "banned"
                      ? "danger"
                      : "neutral"
                  }
                >
                  {k.status}
                </Badge>
                {k.status !== "active" && (
                  <Button variant="outline" size="sm" onClick={() => updateStatus(k, "active")}>
                    Activate
                  </Button>
                )}
                {k.status === "active" && (
                  <Button variant="outline" size="sm" onClick={() => updateStatus(k, "deactivated")}>
                    Deactivate
                  </Button>
                )}
                {k.status !== "banned" && (
                  <Button variant="outline" size="sm" onClick={() => updateStatus(k, "banned")}>
                    Ban
                  </Button>
                )}
                <Button variant="outline" size="sm" onClick={() => onDelete(k.id)}>
                  Delete
                </Button>
              </div>
            </div>
          ))}
        </CardContent>
      </Card>
    </div>
  );
}
