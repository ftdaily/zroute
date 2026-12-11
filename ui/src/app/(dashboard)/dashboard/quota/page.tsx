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
} from "@omniroute/ui-kit";
import { QuotaEntry, zrouteApi } from "@/lib/zrouteApi";

export default function QuotaPage() {
  const [entries, setEntries] = useState<QuotaEntry[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  const load = useCallback(async () => {
    setLoading(true);
    setError(null);
    try {
      setEntries(await zrouteApi.getQuota());
    } catch (e) {
      setError(e instanceof Error ? e.message : "Failed to load quota");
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
          <h1 className="text-2xl font-semibold tracking-tight">Quota &amp; Limits</h1>
          <p className="text-sm text-[var(--ci-muted)]">
            Provider rate-limit and quota snapshots observed from upstream response headers.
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

      <Card>
        <CardHeader>
          <CardTitle>Tracked Connection Quotas ({entries.length})</CardTitle>
          <CardDescription>
            Populated automatically as upstream requests return quota metadata headers.
          </CardDescription>
        </CardHeader>
        <CardContent>
          {loading ? (
            <p className="text-sm text-[var(--ci-muted)]">Loading quota snapshots...</p>
          ) : entries.length === 0 ? (
            <p className="text-sm text-[var(--ci-muted)]">
              No quota snapshots recorded yet. Run inference through a provider connection to populate this view.
            </p>
          ) : (
            <div className="overflow-x-auto">
              <table className="w-full text-sm">
                <thead>
                  <tr className="border-b border-[var(--ci-border)] text-left text-xs text-[var(--ci-muted)]">
                    <th className="py-2 pr-4">Provider</th>
                    <th className="py-2 pr-4">Connection ID</th>
                    <th className="py-2 pr-4">Window</th>
                    <th className="py-2 pr-4">Remaining / Limit</th>
                    <th className="py-2 pr-4">Reset At</th>
                    <th className="py-2">Updated</th>
                  </tr>
                </thead>
                <tbody>
                  {entries.map((q, idx) => (
                    <tr key={`${q.connectionId}-${q.window}-${idx}`} className="border-b border-[var(--ci-border)]/50">
                      <td className="py-2.5 pr-4 font-medium">{q.providerId}</td>
                      <td className="py-2.5 pr-4 font-mono text-xs">{q.connectionId}</td>
                      <td className="py-2.5 pr-4">
                        <Badge variant="outline">{q.window}</Badge>
                      </td>
                      <td className="py-2.5 pr-4 font-mono">
                        {q.remaining ?? "-"} / {q.limit ?? "-"}
                      </td>
                      <td className="py-2.5 pr-4 text-xs">{q.resetAt || "-"}</td>
                      <td className="py-2.5 text-xs text-[var(--ci-muted)]">{q.updatedAt || "-"}</td>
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
