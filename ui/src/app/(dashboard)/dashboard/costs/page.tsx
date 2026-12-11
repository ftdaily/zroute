"use client";

import React, { useCallback, useEffect, useState } from "react";
import { RefreshCw } from "lucide-react";
import {
  Button,
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
  MetricCard,
} from "@omniroute/ui-kit";
import { AnalyticsRow, zrouteApi } from "@/lib/zrouteApi";

// Reference per-1M token rates for local cost estimation when model pricing is not overridden.
const DEFAULT_IN_PER_1M = 1.5;
const DEFAULT_OUT_PER_1M = 6.0;

export default function CostsPage() {
  const [rows, setRows] = useState<AnalyticsRow[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  const load = useCallback(async () => {
    setLoading(true);
    setError(null);
    try {
      setRows(await zrouteApi.listAnalytics());
    } catch (e) {
      setError(e instanceof Error ? e.message : "Failed to load cost metrics");
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    load();
  }, [load]);

  const estimateUsd = (r: AnalyticsRow) =>
    ((r.tokensIn || 0) / 1_000_000) * DEFAULT_IN_PER_1M +
    ((r.tokensOut || 0) / 1_000_000) * DEFAULT_OUT_PER_1M;

  const totalUsd = rows.reduce((sum, r) => sum + estimateUsd(r), 0);
  const cachedTokens = rows.reduce((sum, r) => sum + (r.tokensCached || 0), 0);
  const estSavings = (cachedTokens / 1_000_000) * DEFAULT_IN_PER_1M;

  return (
    <div className="space-y-6">
      <div className="flex items-center justify-between">
        <div>
          <h1 className="text-2xl font-semibold tracking-tight">Costs</h1>
          <p className="text-sm text-[var(--ci-muted)]">
            Client-side cost estimates derived from gateway usage analytics.
          </p>
        </div>
        <Button variant="outline" size="sm" onClick={load} disabled={loading}>
          <RefreshCw className="w-4 h-4 mr-1.5" />
          Refresh
        </Button>
      </div>

      {error && (
        <div className="rounded-lg border border-red-500/30 bg-red-500/10 px-4 py-2 text-sm text-red-500">
          {error}
        </div>
      )}

      <div className="grid gap-4 md:grid-cols-3">
        <MetricCard
          stat={{ format: "text", label: "Estimated Spend", value: `$${totalUsd.toFixed(4)}` }}
        />
        <MetricCard
          stat={{ format: "text", label: "Estimated Cache Savings", value: `$${estSavings.toFixed(4)}` }}
        />
        <MetricCard
          stat={{ format: "text", label: "Analytics Buckets", value: String(rows.length) }}
        />
      </div>

      <Card>
        <CardHeader>
          <CardTitle>Breakdown by Model &amp; Provider</CardTitle>
          <CardDescription>
            Using reference blended rates ($1.50/1M input, $6.00/1M output).
          </CardDescription>
        </CardHeader>
        <CardContent>
          {rows.length === 0 ? (
            <p className="text-sm text-[var(--ci-muted)]">No usage data available yet.</p>
          ) : (
            <div className="overflow-x-auto">
              <table className="w-full text-sm">
                <thead>
                  <tr className="border-b border-[var(--ci-border)] text-left text-xs text-[var(--ci-muted)]">
                    <th className="py-2 pr-4">Day</th>
                    <th className="py-2 pr-4">Provider</th>
                    <th className="py-2 pr-4">Model</th>
                    <th className="py-2 pr-4">Requests</th>
                    <th className="py-2 pr-4">Tokens In / Out</th>
                    <th className="py-2">Est. USD</th>
                  </tr>
                </thead>
                <tbody>
                  {rows.map((r, idx) => (
                    <tr key={`${r.day}-${r.model}-${idx}`} className="border-b border-[var(--ci-border)]/50">
                      <td className="py-2 pr-4">{r.day}</td>
                      <td className="py-2 pr-4">{r.providerId || "-"}</td>
                      <td className="py-2 pr-4 font-mono text-xs">{r.model || "-"}</td>
                      <td className="py-2 pr-4">{r.requests}</td>
                      <td className="py-2 pr-4 font-mono text-xs">
                        {r.tokensIn} / {r.tokensOut}
                      </td>
                      <td className="py-2 font-mono">${estimateUsd(r).toFixed(4)}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </CardContent>
      </Card>
    </div>
  );
}
