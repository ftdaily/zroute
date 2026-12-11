"use client";

import React, { useCallback, useEffect, useState } from "react";
import { Eye, RefreshCw } from "lucide-react";
import {
  Badge,
  Button,
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@omniroute/ui-kit";
import { CallLogItem, zrouteApi } from "@/lib/zrouteApi";

export default function LogsPage() {
  const [source, setSource] = useState<"hot" | "archive">("hot");
  const [logs, setLogs] = useState<CallLogItem[]>([]);
  const [selected, setSelected] = useState<CallLogItem | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  const load = useCallback(async () => {
    setLoading(true);
    setError(null);
    try {
      const items = await zrouteApi.listCallLogs(source, 50);
      setLogs(items);
    } catch (e) {
      setError(e instanceof Error ? e.message : "Failed to load call logs");
    } finally {
      setLoading(false);
    }
  }, [source]);

  useEffect(() => {
    load();
  }, [load]);

  const inspectLog = async (id: string) => {
    try {
      const detail = await zrouteApi.getCallLog(id, source);
      setSelected(detail);
    } catch (e) {
      setError(e instanceof Error ? e.message : "Failed to load log detail");
    }
  };

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="text-2xl font-semibold tracking-tight">Call Logs</h1>
          <p className="text-sm text-[var(--ci-muted)]">
            Redacted request and response telemetry from hot PostgreSQL or archived Garage S3 partitions.
          </p>
        </div>
        <div className="flex items-center gap-2">
          <select
            className="h-9 rounded-md border border-[var(--ci-border)] bg-[var(--ci-surface)] px-3 text-sm"
            value={source}
            onChange={(e) => {
              setSelected(null);
              setSource(e.target.value as "hot" | "archive");
            }}
          >
            <option value="hot">Hot (PostgreSQL)</option>
            <option value="archive">Archive (Garage S3)</option>
          </select>
          <Button variant="outline" size="sm" onClick={load} disabled={loading}>
            <RefreshCw className="w-4 h-4 mr-1.5" />
            Refresh
          </Button>
        </div>
      </div>

      {error && (
        <div className="rounded-lg border border-red-500/30 bg-red-500/10 px-4 py-2 text-sm text-red-500">
          {error}
        </div>
      )}

      <div className="grid gap-6 lg:grid-cols-3">
        <Card className="lg:col-span-2">
          <CardHeader>
            <CardTitle>
              {source === "hot" ? "Hot Partition Logs" : "Archived Garage S3 Logs"} ({logs.length})
            </CardTitle>
            <CardDescription>
              Authorization headers and API secrets are redacted prior to persistence.
            </CardDescription>
          </CardHeader>
          <CardContent>
            {loading ? (
              <p className="text-sm text-[var(--ci-muted)]">Loading logs...</p>
            ) : logs.length === 0 ? (
              <p className="text-sm text-[var(--ci-muted)]">No logs in {source} storage.</p>
            ) : (
              <div className="overflow-x-auto">
                <table className="w-full text-sm">
                  <thead>
                    <tr className="border-b border-[var(--ci-border)] text-left text-xs text-[var(--ci-muted)]">
                      <th className="py-2 pr-3">Model</th>
                      <th className="py-2 pr-3">Status</th>
                      <th className="py-2 pr-3">Tokens</th>
                      <th className="py-2 pr-3">Compression</th>
                      <th className="py-2 pr-3">Latency</th>
                      <th className="py-2 text-right">Inspect</th>
                    </tr>
                  </thead>
                  <tbody>
                    {logs.map((l) => (
                      <tr key={l.id} className="border-b border-[var(--ci-border)]/50">
                        <td className="py-2 pr-3 font-mono text-xs">{l.modelRequested}</td>
                        <td className="py-2 pr-3">
                          <Badge variant={l.statusCode && l.statusCode < 400 ? "default" : "destructive"}>
                            {l.statusCode ?? "-"}
                          </Badge>
                        </td>
                        <td className="py-2 pr-3 font-mono text-xs">
                          {(l.tokensIn ?? 0) + (l.tokensOut ?? 0)}
                        </td>
                        <td className="py-2 pr-3 text-xs">{l.compressionOutcome || "-"}</td>
                        <td className="py-2 pr-3 text-xs">{l.latencyMs ?? "-"} ms</td>
                        <td className="py-2 text-right">
                          <Button variant="ghost" size="sm" onClick={() => inspectLog(l.id)}>
                            <Eye className="w-3.5 h-3.5" />
                          </Button>
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </CardContent>
        </Card>

        <Card>
          <CardHeader>
            <CardTitle>Payload Detail</CardTitle>
            <CardDescription>Select a row to inspect redacted headers and bodies.</CardDescription>
          </CardHeader>
          <CardContent>
            {!selected ? (
              <p className="text-sm text-[var(--ci-muted)]">No log selected.</p>
            ) : (
              <pre className="max-h-[480px] overflow-auto rounded-lg bg-black/5 dark:bg-white/5 p-3 text-xs font-mono">
                {JSON.stringify(selected, null, 2)}
              </pre>
            )}
          </CardContent>
        </Card>
      </div>
    </div>
  );
}
