"use client";

import React, { useCallback, useEffect, useState } from "react";
import { Play, RefreshCw } from "lucide-react";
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
  Textarea,
} from "@omniroute/ui-kit";
import { zrouteApi } from "@/lib/zrouteApi";

export default function CompressionPage() {
  const [statusData, setStatusData] = useState<unknown>(null);
  const [enginesData, setEnginesData] = useState<unknown>(null);
  const [profile, setProfile] = useState("adaptive_safe");
  const [engine, setEngine] = useState("lite");
  const [sampleText, setSampleText] = useState(
    '{"messages":[{"role":"user","content":"Please summarize this repeated log output: OK OK OK OK"}]}'
  );
  const [previewResult, setPreviewResult] = useState<unknown>(null);
  const [recoveryRef, setRecoveryRef] = useState("");
  const [recoverySession, setRecoverySession] = useState("");
  const [recoveryResult, setRecoveryResult] = useState<unknown>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  const load = useCallback(async () => {
    setLoading(true);
    setError(null);
    try {
      const [st, eng] = await Promise.all([
        zrouteApi.mcpCallTool("omniroute_compression_status", {}),
        zrouteApi.mcpCallTool("omniroute_list_compression_engines", {}),
      ]);
      setStatusData(st);
      setEnginesData(eng);
    } catch (e) {
      setError(
        e instanceof Error
          ? e.message
          : "Failed to query compression tools (check Inference Key scopes)"
      );
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    load();
  }, [load]);

  const handlePreview = async (e: React.FormEvent) => {
    e.preventDefault();
    setError(null);
    try {
      const res = await zrouteApi.mcpCallTool("omniroute_compression_preview", {
        engine,
        profile,
        content: sampleText,
      });
      setPreviewResult(res);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Compression preview failed");
    }
  };

  const handleRetrieve = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!recoveryRef.trim()) return;
    setError(null);
    try {
      const res = await zrouteApi.mcpCallTool("omniroute_ccr_retrieve", {
        ref: recoveryRef.trim(),
        sessionId: recoverySession.trim() || undefined,
      });
      setRecoveryResult(res);
    } catch (err) {
      setError(err instanceof Error ? err.message : "CCR retrieve failed");
    }
  };

  return (
    <div className="space-y-6">
      <div className="flex items-center justify-between">
        <div>
          <h1 className="text-2xl font-semibold tracking-tight">Compression &amp; Context</h1>
          <p className="text-sm text-[var(--ci-muted)]">
            Adaptive Safe (default), Balanced, and Aggressive profiles across Rust dataplane &amp; Go trim2 engines.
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

      <div className="grid gap-4 md:grid-cols-2">
        <Card>
          <CardHeader>
            <CardTitle className="flex items-center gap-2">
              <span>Dispatcher Status</span>
              <Badge variant="outline">Neural OFF</Badge>
            </CardTitle>
            <CardDescription>Live output from omniroute_compression_status</CardDescription>
          </CardHeader>
          <CardContent>
            <pre className="max-h-60 overflow-auto rounded-lg bg-black/5 dark:bg-white/5 p-3 text-xs font-mono">
              {statusData ? JSON.stringify(statusData, null, 2) : "Loading..."}
            </pre>
          </CardContent>
        </Card>

        <Card>
          <CardHeader>
            <CardTitle>Registered Engines</CardTitle>
            <CardDescription>Live output from omniroute_list_compression_engines</CardDescription>
          </CardHeader>
          <CardContent>
            <pre className="max-h-60 overflow-auto rounded-lg bg-black/5 dark:bg-white/5 p-3 text-xs font-mono">
              {enginesData ? JSON.stringify(enginesData, null, 2) : "Loading..."}
            </pre>
          </CardContent>
        </Card>
      </div>

      <Card>
        <CardHeader>
          <CardTitle>Compression Preview</CardTitle>
          <CardDescription>
            Test engine + profile behavior without sending an upstream request.
          </CardDescription>
        </CardHeader>
        <CardContent>
          <form onSubmit={handlePreview} className="space-y-4">
            <div className="grid gap-4 md:grid-cols-2">
              <div className="space-y-1.5">
                <Label htmlFor="cmp-profile">Profile</Label>
                <select
                  id="cmp-profile"
                  className="w-full h-9 rounded-md border border-[var(--ci-border)] bg-[var(--ci-surface)] px-3 text-sm"
                  value={profile}
                  onChange={(e) => setProfile(e.target.value)}
                >
                  <option value="adaptive_safe">Adaptive Safe (default — caveman passthrough)</option>
                  <option value="balanced">Balanced (caveman allowed if recovery active)</option>
                  <option value="aggressive">Aggressive</option>
                </select>
              </div>
              <div className="space-y-1.5">
                <Label htmlFor="cmp-engine">Engine</Label>
                <select
                  id="cmp-engine"
                  className="w-full h-9 rounded-md border border-[var(--ci-border)] bg-[var(--ci-surface)] px-3 text-sm"
                  value={engine}
                  onChange={(e) => setEngine(e.target.value)}
                >
                  <option value="lite">lite</option>
                  <option value="tool-schema">tool-schema</option>
                  <option value="session-dedup">session-dedup</option>
                  <option value="headroom">headroom</option>
                  <option value="rtk">rtk</option>
                  <option value="caveman">caveman (trim2)</option>
                </select>
              </div>
            </div>
            <Textarea
              rows={4}
              value={sampleText}
              onChange={(e) => setSampleText(e.target.value)}
              className="font-mono text-xs"
            />
            <Button type="submit">
              <Play className="w-4 h-4 mr-1.5" />
              Run Preview
            </Button>
          </form>
          {previewResult !== null && (
            <pre className="mt-4 max-h-64 overflow-auto rounded-lg bg-black/5 dark:bg-white/5 p-3 text-xs font-mono">
              {JSON.stringify(previewResult, null, 2)}
            </pre>
          )}
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle>CCR Recovery Lookup (ADR-018)</CardTitle>
          <CardDescription>
            Retrieve original uncompressed payload blocks via omniroute_ccr_retrieve.
          </CardDescription>
        </CardHeader>
        <CardContent>
          <form onSubmit={handleRetrieve} className="grid gap-3 md:grid-cols-3 items-end">
            <div className="space-y-1.5">
              <Label htmlFor="ccr-ref">Recovery Ref / SHA-256</Label>
              <Input
                id="ccr-ref"
                placeholder="sha256:..."
                value={recoveryRef}
                onChange={(e) => setRecoveryRef(e.target.value)}
              />
            </div>
            <div className="space-y-1.5">
              <Label htmlFor="ccr-sess">Session ID (optional)</Label>
              <Input
                id="ccr-sess"
                placeholder="sess-..."
                value={recoverySession}
                onChange={(e) => setRecoverySession(e.target.value)}
              />
            </div>
            <Button type="submit" variant="outline">
              Retrieve Original
            </Button>
          </form>
          {recoveryResult !== null && (
            <pre className="mt-4 max-h-64 overflow-auto rounded-lg bg-black/5 dark:bg-white/5 p-3 text-xs font-mono">
              {JSON.stringify(recoveryResult, null, 2)}
            </pre>
          )}
        </CardContent>
      </Card>
    </div>
  );
}
