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
import { ProviderItem, zrouteApi } from "@/lib/zrouteApi";

export default function ProvidersPage() {
  const [providers, setProviders] = useState<ProviderItem[]>([]);
  const [providerId, setProviderId] = useState("openai");
  const [name, setName] = useState("");
  const [authType, setAuthType] = useState<"api_key" | "oauth">("api_key");
  const [secret, setSecret] = useState("");
  const [priority, setPriority] = useState(1);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);

  async function refresh() {
    try {
      setProviders(await zrouteApi.listProviders());
      setError("");
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to load providers");
    }
  }

  useEffect(() => {
    refresh();
  }, []);

  async function onCreate(e: React.FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      await zrouteApi.createProvider({
        providerId,
        name: name.trim(),
        authType,
        credentials:
          authType === "api_key" ? { apiKey: secret.trim() } : { accessToken: secret.trim() },
        priority: Number(priority) || 1,
      });
      setName("");
      setSecret("");
      await refresh();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Create failed");
    } finally {
      setBusy(false);
    }
  }

  async function toggleStatus(p: ProviderItem) {
    const next = p.status === "active" ? "disabled" : "active";
    try {
      await zrouteApi.patchProvider(p.id, { status: next });
      await refresh();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Update failed");
    }
  }

  async function onDelete(id: string) {
    try {
      await zrouteApi.deleteProvider(id);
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

      <Card>
        <CardHeader>
          <CardTitle>Add Provider Connection</CardTitle>
          <CardDescription>
            Credentials are encrypted at rest with AES-256-GCM and never returned in responses.
          </CardDescription>
        </CardHeader>
        <CardContent>
          <form onSubmit={onCreate} className="grid grid-cols-1 md:grid-cols-5 gap-3 items-end">
            <div className="space-y-1">
              <Label>Provider</Label>
              <select
                value={providerId}
                onChange={(e) => setProviderId(e.target.value)}
                className="w-full h-9 rounded-md border border-[var(--ci-border)] bg-[var(--ci-bg)] px-2.5 text-sm"
              >
                <option value="openai">openai</option>
                <option value="anthropic">anthropic</option>
                <option value="claude-code-compatible">claude-code-compatible</option>
              </select>
            </div>
            <div className="space-y-1">
              <Label>Connection Name</Label>
              <Input
                required
                placeholder="primary-openai"
                value={name}
                onChange={(e) => setName(e.target.value)}
              />
            </div>
            <div className="space-y-1">
              <Label>Auth Type</Label>
              <select
                value={authType}
                onChange={(e) => setAuthType(e.target.value as "api_key" | "oauth")}
                className="w-full h-9 rounded-md border border-[var(--ci-border)] bg-[var(--ci-bg)] px-2.5 text-sm"
              >
                <option value="api_key">api_key</option>
                <option value="oauth">oauth</option>
              </select>
            </div>
            <div className="space-y-1">
              <Label>{authType === "api_key" ? "API Key" : "Access Token"}</Label>
              <Input
                required
                type="password"
                placeholder="sk-..."
                value={secret}
                onChange={(e) => setSecret(e.target.value)}
              />
            </div>
            <div className="flex gap-2">
              <Input
                type="number"
                className="w-20"
                value={priority}
                onChange={(e) => setPriority(Number(e.target.value))}
                title="Priority"
              />
              <Button type="submit" disabled={busy}>
                {busy ? "Saving..." : "Add"}
              </Button>
            </div>
          </form>
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle>Configured Providers ({providers.length})</CardTitle>
        </CardHeader>
        <CardContent className="space-y-2">
          {providers.map((p) => (
            <div
              key={p.id}
              className="flex items-center justify-between p-3 rounded-md border border-[var(--ci-border)]"
            >
              <div className="flex items-center gap-3">
                <img
                  src={`/providers/${p.providerId === "claude-code-compatible" ? "claude" : p.providerId}.svg`}
                  alt={p.providerId}
                  className="w-6 h-6"
                />
                <div>
                  <div className="font-medium text-sm">{p.name}</div>
                  <div className="text-xs text-[var(--ci-fg-muted)]">
                    {p.providerId} · {p.authType} · priority {p.priority} · id {p.id}
                  </div>
                </div>
              </div>
              <div className="flex items-center gap-2">
                <Badge tone={p.status === "active" ? "success" : "neutral"}>{p.status}</Badge>
                <Button variant="outline" size="sm" onClick={() => toggleStatus(p)}>
                  {p.status === "active" ? "Disable" : "Enable"}
                </Button>
                <Button variant="outline" size="sm" onClick={() => onDelete(p.id)}>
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
