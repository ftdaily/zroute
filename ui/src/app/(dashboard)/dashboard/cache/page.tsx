"use client";

import React, { useCallback, useEffect, useState } from "react";
import { RefreshCw, Trash2 } from "lucide-react";
import {
  Button,
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@omniroute/ui-kit";
import { zrouteApi } from "@/lib/zrouteApi";

export default function CachePage() {
  const [stats, setStats] = useState<unknown>(null);
  const [ccrStats, setCcrStats] = useState<unknown>(null);
  const [loading, setLoading] = useState(true);
  const [flushing, setFlushing] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [message, setMessage] = useState<string | null>(null);

  const load = useCallback(async () => {
    setLoading(true);
    setError(null);
    try {
      const [c, r] = await Promise.all([
        zrouteApi.mcpCallTool("omniroute_cache_stats", {}),
        zrouteApi.mcpCallTool("omniroute_ccr_stats", {}),
      ]);
      setStats(c);
      setCcrStats(r);
    } catch (e) {
      setError(
        e instanceof Error
          ? e.message
          : "Failed to load cache stats (ensure Inference Key has MCP scopes)"
      );
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    load();
  }, [load]);

  const handleFlush = async () => {
    setFlushing(true);
    setError(null);
    setMessage(null);
    try {
      const res = await zrouteApi.mcpCallTool("omniroute_cache_flush", {});
      setMessage(`Cache flush invoked: ${JSON.stringify(res)}`);
      await load();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Cache flush failed");
    } finally {
      setFlushing(false);
    }
  };

  return (
    <div className="space-y-6">
      <div className="flex items-center justify-between">
        <div>
          <h1 className="text-2xl font-semibold tracking-tight">Cache (Valkey-Cache &amp; CCR)</h1>
          <p className="text-sm text-[var(--ci-muted)]">
            Exact/semantic cache statistics and recovery store telemetry via MCP bridge.
          </p>
        </div>
        <div className="flex items-center gap-2">
          <Button variant="outline" size="sm" onClick={load} disabled={loading}>
            <RefreshCw className="w-4 h-4 mr-1.5" />
            Refresh
          </Button>
          <Button variant="destructive" size="sm" onClick={handleFlush} disabled={flushing}>
            <Trash2 className="w-4 h-4 mr-1.5" />
            {flushing ? "Flushing..." : "Flush Cache"}
          </Button>
        </div>
      </div>

      {error && (
        <div className="rounded-lg border border-red-500/30 bg-red-500/10 px-4 py-2 text-sm text-red-500">
          {error}
        </div>
      )}
      {message && (
        <div className="rounded-lg border border-emerald-500/30 bg-emerald-500/10 px-4 py-2 text-sm text-emerald-600 dark:text-emerald-400">
          {message}
        </div>
      )}

      <div className="grid gap-6 md:grid-cols-2">
        <Card>
          <CardHeader>
            <CardTitle>Valkey-Cache Stats</CardTitle>
            <CardDescription>Exact &amp; semantic cache (allkeys-lfu, isolated from Valkey-State).</CardDescription>
          </CardHeader>
          <CardContent>
            <pre className="max-h-72 overflow-auto rounded-lg bg-black/5 dark:bg-white/5 p-3 text-xs font-mono">
              {stats ? JSON.stringify(stats, null, 2) : "Loading..."}
            </pre>
          </CardContent>
        </Card>

        <Card>
          <CardHeader>
            <CardTitle>CCR Recovery Stats</CardTitle>
            <CardDescription>Content-addressed recovery store telemetry.</CardDescription>
          </CardHeader>
          <CardContent>
            <pre className="max-h-72 overflow-auto rounded-lg bg-black/5 dark:bg-white/5 p-3 text-xs font-mono">
              {ccrStats ? JSON.stringify(ccrStats, null, 2) : "Loading..."}
            </pre>
          </CardContent>
        </Card>
      </div>
    </div>
  );
}
