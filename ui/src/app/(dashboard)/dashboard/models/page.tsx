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
  Input,
} from "@omniroute/ui-kit";
import { zrouteApi } from "@/lib/zrouteApi";

export default function ModelsPage() {
  const [models, setModels] = useState<Array<{ id: string; owned_by?: string }>>([]);
  const [filter, setFilter] = useState("");
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  const load = useCallback(async () => {
    setLoading(true);
    setError(null);
    try {
      setModels(await zrouteApi.listModels());
    } catch (e) {
      setError(
        e instanceof Error
          ? e.message
          : "Failed to load /v1/models (ensure Inference Key is set in the top bar)"
      );
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    load();
  }, [load]);

  const filtered = models.filter((m) =>
    m.id.toLowerCase().includes(filter.trim().toLowerCase())
  );

  return (
    <div className="space-y-6">
      <div className="flex items-center justify-between">
        <div>
          <h1 className="text-2xl font-semibold tracking-tight">Models</h1>
          <p className="text-sm text-[var(--ci-muted)]">
            Models and combos exposed by GET /v1/models for your current Inference Key.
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
          <CardTitle>Available Models ({filtered.length})</CardTitle>
          <CardDescription>Filtered by key policy allowedModels.</CardDescription>
        </CardHeader>
        <CardContent className="space-y-4">
          <Input
            placeholder="Filter model IDs..."
            value={filter}
            onChange={(e) => setFilter(e.target.value)}
          />
          {loading ? (
            <p className="text-sm text-[var(--ci-muted)]">Loading models...</p>
          ) : filtered.length === 0 ? (
            <p className="text-sm text-[var(--ci-muted)]">No models returned.</p>
          ) : (
            <div className="grid gap-2 md:grid-cols-2 lg:grid-cols-3">
              {filtered.map((m) => (
                <div
                  key={m.id}
                  className="flex items-center justify-between rounded-lg border border-[var(--ci-border)] px-3 py-2"
                >
                  <span className="font-mono text-xs">{m.id}</span>
                  {m.owned_by && <Badge variant="outline">{m.owned_by}</Badge>}
                </div>
              ))}
            </div>
          )}
        </CardContent>
      </Card>
    </div>
  );
}
