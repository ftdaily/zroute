"use client";

import React, { useCallback, useEffect, useState } from "react";
import { RefreshCw } from "lucide-react";
import {
  Bar,
  BarChart,
  CartesianGrid,
  ResponsiveContainer,
  Tooltip,
  XAxis,
  YAxis,
} from "recharts";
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

export default function AnalyticsPage() {
  const [rows, setRows] = useState<AnalyticsRow[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  const load = useCallback(async () => {
    setLoading(true);
    setError(null);
    try {
      setRows(await zrouteApi.listAnalytics());
    } catch (e) {
      setError(e instanceof Error ? e.message : "Failed to load analytics");
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    load();
  }, [load]);

  const totals = rows.reduce(
    (acc, r) => ({
      requests: acc.requests + (r.requests || 0),
      errors: acc.errors + (r.errors || 0),
      tokensIn: acc.tokensIn + (r.tokensIn || 0),
      tokensOut: acc.tokensOut + (r.tokensOut || 0),
      tokensCached: acc.tokensCached + (r.tokensCached || 0),
    }),
    { requests: 0, errors: 0, tokensIn: 0, tokensOut: 0, tokensCached: 0 }
  );

  return (
    <div className="space-y-6">
      <div className="flex items-center justify-between">
        <div>
          <h1 className="text-2xl font-semibold tracking-tight">Analytics &amp; Usage</h1>
          <p className="text-sm text-[var(--ci-muted)]">
            Aggregated request volume, token throughput, and cache savings from PostgreSQL.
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

      <div className="grid gap-4 md:grid-cols-4">
        <MetricCard stat={{ format: "text", label: "Total Requests", value: String(totals.requests) }} />
        <MetricCard stat={{ format: "text", label: "Errors", value: String(totals.errors) }} />
        <MetricCard
          stat={{
            format: "text",
            label: "Input / Output Tokens",
            value: `${totals.tokensIn.toLocaleString()} / ${totals.tokensOut.toLocaleString()}`,
          }}
        />
        <MetricCard
          stat={{
            format: "text",
            label: "Cached Tokens",
            value: totals.tokensCached.toLocaleString(),
          }}
        />
      </div>

      <Card>
        <CardHeader>
          <CardTitle>Daily Token Throughput</CardTitle>
          <CardDescription>Tokens in vs tokens out by day and model.</CardDescription>
        </CardHeader>
        <CardContent className="h-72">
          {rows.length === 0 ? (
            <p className="text-sm text-[var(--ci-muted)]">No analytics records yet.</p>
          ) : (
            <ResponsiveContainer width="100%" height="100%">
              <BarChart data={rows}>
                <CartesianGrid strokeDasharray="3 3" opacity={0.2} />
                <XAxis dataKey="day" fontSize={12} />
                <YAxis fontSize={12} />
                <Tooltip />
                <Bar dataKey="tokensIn" name="Tokens In" fill="var(--ci-accent, #6366f1)" />
                <Bar dataKey="tokensOut" name="Tokens Out" fill="#10b981" />
              </BarChart>
            </ResponsiveContainer>
          )}
        </CardContent>
      </Card>
    </div>
  );
}
