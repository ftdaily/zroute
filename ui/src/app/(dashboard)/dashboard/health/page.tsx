"use client";

import React, { useCallback, useEffect, useState } from "react";
import { RefreshCw } from "lucide-react";
import {
  Badge,
  Button,
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
  MetricCard,
} from "@omniroute/ui-kit";
import { zrouteApi } from "@/lib/zrouteApi";

export default function HealthPage() {
  const [health, setHealth] = useState<{ status: string; version: string } | null>(null);
  const [mcpStatus, setMcpStatus] = useState<Record<string, unknown> | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  const load = useCallback(async () => {
    setLoading(true);
    setError(null);
    try {
      const h = await zrouteApi.health();
      setHealth(h);
      try {
        setMcpStatus(await zrouteApi.mcpStatus());
      } catch {
        setMcpStatus(null);
      }
    } catch (e) {
      setError(e instanceof Error ? e.message : "Failed to reach /api/health");
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    load();
  }, [load]);

  return (
    <div className="space-y-6">
      <div className="flex items-center justify-between">
        <div>
          <h1 className="text-2xl font-semibold tracking-tight">System Health</h1>
          <p className="text-sm text-[var(--ci-muted)]">
            Gateway liveness, version, and MCP subsystem status.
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
        <MetricCard stat={{ format: "text", label: "Gateway Status", value: health?.status || "unknown" }} />
        <MetricCard stat={{ format: "text", label: "Build Version", value: health?.version || "-" }} />
        <MetricCard
          stat={{
            format: "text",
            label: "MCP Endpoint",
            value: mcpStatus ? "Available" : "Auth Required / N/A",
          }}
        />
      </div>

      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2">
            <span>Raw Health Payload</span>
            <Badge variant={health?.status === "ok" ? "default" : "destructive"}>
              {health?.status || "offline"}
            </Badge>
          </CardTitle>
          <CardDescription>Returned by GET /api/health</CardDescription>
        </CardHeader>
        <CardContent>
          <pre className="rounded-lg bg-black/5 dark:bg-white/5 p-3 text-xs font-mono">
            {JSON.stringify({ health, mcpStatus }, null, 2)}
          </pre>
        </CardContent>
      </Card>
    </div>
  );
}
