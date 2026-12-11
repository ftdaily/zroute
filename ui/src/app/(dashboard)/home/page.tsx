"use client";

import React, { useEffect, useState } from "react";
import { Badge, Card, CardContent, CardDescription, CardHeader, CardTitle, MetricCard } from "@omniroute/ui-kit";
import { CallLogItem, ComboItem, ProviderItem, QuotaEntry, ApiKeyItem, zrouteApi } from "@/lib/zrouteApi";

export default function HomePage() {
  const [health, setHealth] = useState<{ status: string; version: string } | null>(null);
  const [providers, setProviders] = useState<ProviderItem[]>([]);
  const [keys, setKeys] = useState<ApiKeyItem[]>([]);
  const [combos, setCombos] = useState<ComboItem[]>([]);
  const [quotas, setQuotas] = useState<QuotaEntry[]>([]);
  const [logs, setLogs] = useState<CallLogItem[]>([]);
  const [topologyStatus, setTopologyStatus] = useState("connecting");
  const [error, setError] = useState("");

  useEffect(() => {
    let active = true;
    async function load() {
      try {
        const [h, p, k, c, q, l] = await Promise.all([
          zrouteApi.health(),
          zrouteApi.listProviders(),
          zrouteApi.listKeys(),
          zrouteApi.listCombos(),
          zrouteApi.getQuota(),
          zrouteApi.listCallLogs("hot", 10),
        ]);
        if (!active) return;
        setHealth(h);
        setProviders(p);
        setKeys(k);
        setCombos(c);
        setQuotas(q);
        setLogs(l);
      } catch (err) {
        if (active) setError(err instanceof Error ? err.message : "Failed to load overview");
      }
    }
    load();

    // Connect SSE topology stream if browser supports EventSource
    const es = new EventSource("/api/events/topology");
    es.onopen = () => active && setTopologyStatus("connected");
    es.onerror = () => active && setTopologyStatus("degraded");
    return () => {
      active = false;
      es.close();
    };
  }, []);

  return (
    <div className="space-y-6">
      {error && (
        <div className="p-3 rounded-md border border-red-500/40 bg-red-500/10 text-sm text-red-300">
          {error}
        </div>
      )}

      <div className="grid grid-cols-1 md:grid-cols-2 xl:grid-cols-4 gap-4">
        <MetricCard
          stat={{
            format: "text",
            label: "Gateway Health",
            value: health?.status === "ok" ? "Healthy" : health?.status || "...",
          }}
          comparison={`Version ${health?.version || "0.1.1"}`}
        />
        <MetricCard
          stat={{
            format: "text",
            label: "Active Providers",
            value: String(providers.filter((p) => p.status === "active").length),
          }}
          comparison={`${providers.length} total connections`}
        />
        <MetricCard
          stat={{
            format: "text",
            label: "API Keys",
            value: String(keys.filter((k) => k.status === "active").length),
          }}
          comparison={`${keys.length} total issued`}
        />
        <MetricCard
          stat={{
            format: "text",
            label: "Combos & Quotas",
            value: `${combos.length} / ${quotas.length}`,
          }}
          comparison={`Topology SSE: ${topologyStatus}`}
        />
      </div>

      <div className="grid grid-cols-1 lg:grid-cols-2 gap-6">
        <Card>
          <CardHeader>
            <CardTitle>Provider Connections</CardTitle>
            <CardDescription>Encrypted connections stored in PostgreSQL</CardDescription>
          </CardHeader>
          <CardContent className="space-y-2">
            {providers.length === 0 ? (
              <div className="text-sm text-[var(--ci-fg-muted)]">No providers configured yet.</div>
            ) : (
              providers.slice(0, 8).map((p) => (
                <div
                  key={p.id}
                  className="flex items-center justify-between py-2 border-b border-[var(--ci-border)] last:border-0 text-sm"
                >
                  <div className="flex items-center gap-2.5">
                    <img
                      src={`/providers/${p.providerId === "claude-code-compatible" ? "claude" : p.providerId}.svg`}
                      alt={p.providerId}
                      className="w-5 h-5"
                    />
                    <div>
                      <div className="font-medium">{p.name}</div>
                      <div className="text-xs text-[var(--ci-fg-muted)]">
                        {p.providerId} · {p.authType}
                      </div>
                    </div>
                  </div>
                  <Badge tone={p.status === "active" ? "success" : "neutral"}>{p.status}</Badge>
                </div>
              ))
            )}
          </CardContent>
        </Card>

        <Card>
          <CardHeader>
            <CardTitle>Recent Call Logs</CardTitle>
            <CardDescription>Latest redacted requests from PostgreSQL hot window</CardDescription>
          </CardHeader>
          <CardContent className="space-y-2">
            {logs.length === 0 ? (
              <div className="text-sm text-[var(--ci-fg-muted)]">No call logs recorded yet.</div>
            ) : (
              logs.map((l) => (
                <div
                  key={l.id}
                  className="flex items-center justify-between py-2 border-b border-[var(--ci-border)] last:border-0 text-sm"
                >
                  <div>
                    <div className="font-medium">{l.modelRequested}</div>
                    <div className="text-xs text-[var(--ci-fg-muted)]">
                      {l.providerId || "-"} · {l.latencyMs ?? 0}ms · {l.compressionOutcome || "SKIPPED_POLICY"}
                    </div>
                  </div>
                  <Badge tone={(l.statusCode || 0) < 400 ? "success" : "danger"}>
                    {l.statusCode ?? "-"}
                  </Badge>
                </div>
              ))
            )}
          </CardContent>
        </Card>
      </div>
    </div>
  );
}
