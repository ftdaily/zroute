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
import { MCPToolDef, zrouteApi } from "@/lib/zrouteApi";

export default function McpPage() {
  const [status, setStatus] = useState<Record<string, unknown> | null>(null);
  const [tools, setTools] = useState<MCPToolDef[]>([]);
  const [sid, setSid] = useState<string>("");
  const [filter, setFilter] = useState("");
  const [selectedTool, setSelectedTool] = useState<string>("omniroute_compression_status");
  const [argsJson, setArgsJson] = useState<string>("{}");
  const [callOutput, setCallOutput] = useState<string>("");
  const [loading, setLoading] = useState(true);
  const [calling, setCalling] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const load = useCallback(async () => {
    setLoading(true);
    setError(null);
    try {
      const st = await zrouteApi.mcpStatus();
      setStatus(st);
      const res = await zrouteApi.mcpListTools();
      setSid(res.sid);
      setTools(res.tools);
      if (res.tools.length > 0 && !res.tools.some((t) => t.name === selectedTool)) {
        setSelectedTool(res.tools[0].name);
      }
    } catch (e) {
      setError(
        e instanceof Error
          ? e.message
          : "Failed to query MCP (ensure an Inference Key with MCP scopes is set in the top bar)"
      );
    } finally {
      setLoading(false);
    }
  }, [selectedTool]);

  useEffect(() => {
    load();
  }, [load]);

  const handleCall = async (e: React.FormEvent) => {
    e.preventDefault();
    setCalling(true);
    setError(null);
    try {
      const parsed = argsJson.trim() ? JSON.parse(argsJson) : {};
      const out = await zrouteApi.mcpCallTool(selectedTool, parsed, sid || undefined);
      setCallOutput(JSON.stringify(out, null, 2));
    } catch (err) {
      setError(err instanceof Error ? err.message : "MCP tools/call failed");
    } finally {
      setCalling(false);
    }
  };

  const filtered = tools.filter((t) =>
    t.name.toLowerCase().includes(filter.trim().toLowerCase())
  );

  return (
    <div className="space-y-6">
      <div className="flex items-center justify-between">
        <div>
          <h1 className="text-2xl font-semibold tracking-tight">MCP Server (44 KEEP Tools)</h1>
          <p className="text-sm text-[var(--ci-muted)]">
            Inspect live MCP tools/list and invoke tools over Streamable HTTP (/api/mcp/stream).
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

      <div className="flex flex-wrap items-center gap-3 text-xs">
        <Badge variant="outline">Registered Tools: {tools.length}</Badge>
        {sid && <Badge variant="secondary">Session: {sid.slice(0, 12)}...</Badge>}
        {status && (
          <Badge variant="default">
            Status: {String((status as { status?: string }).status || "ready")}
          </Badge>
        )}
      </div>

      <div className="grid gap-6 lg:grid-cols-2">
        <Card>
          <CardHeader>
            <CardTitle>Tools Catalog ({filtered.length})</CardTitle>
            <CardDescription>Click a tool to load it into the tester.</CardDescription>
          </CardHeader>
          <CardContent className="space-y-3">
            <Input
              placeholder="Filter tools by name..."
              value={filter}
              onChange={(e) => setFilter(e.target.value)}
            />
            <div className="max-h-[420px] overflow-y-auto space-y-2 pr-1">
              {loading ? (
                <p className="text-sm text-[var(--ci-muted)]">Loading tools/list...</p>
              ) : filtered.length === 0 ? (
                <p className="text-sm text-[var(--ci-muted)]">
                  No tools returned. Set an Inference Key with MCP scopes in the top bar.
                </p>
              ) : (
                filtered.map((t) => (
                  <button
                    key={t.name}
                    type="button"
                    onClick={() => setSelectedTool(t.name)}
                    className={`w-full text-left rounded-lg border p-2.5 transition-colors ${
                      selectedTool === t.name
                        ? "border-[var(--ci-accent)] bg-[var(--ci-accent)]/10"
                        : "border-[var(--ci-border)] hover:bg-black/5 dark:hover:bg-white/5"
                    }`}
                  >
                    <div className="font-mono text-xs font-medium">{t.name}</div>
                    {t.description && (
                      <div className="text-xs text-[var(--ci-muted)] mt-0.5 line-clamp-2">
                        {t.description}
                      </div>
                    )}
                  </button>
                ))
              )}
            </div>
          </CardContent>
        </Card>

        <Card>
          <CardHeader>
            <CardTitle>Tool Tester</CardTitle>
            <CardDescription>Execute tools/call with JSON arguments.</CardDescription>
          </CardHeader>
          <CardContent>
            <form onSubmit={handleCall} className="space-y-4">
              <div className="space-y-1.5">
                <Label htmlFor="mcp-tool-name">Tool Name</Label>
                <Input
                  id="mcp-tool-name"
                  value={selectedTool}
                  onChange={(e) => setSelectedTool(e.target.value)}
                  className="font-mono text-xs"
                />
              </div>
              <div className="space-y-1.5">
                <Label htmlFor="mcp-tool-args">Arguments (JSON)</Label>
                <Textarea
                  id="mcp-tool-args"
                  rows={5}
                  value={argsJson}
                  onChange={(e) => setArgsJson(e.target.value)}
                  className="font-mono text-xs"
                />
              </div>
              <Button type="submit" disabled={calling}>
                <Play className="w-4 h-4 mr-1.5" />
                {calling ? "Calling..." : "Run tools/call"}
              </Button>
            </form>

            {callOutput && (
              <pre className="mt-4 max-h-72 overflow-auto rounded-lg bg-black/5 dark:bg-white/5 p-3 text-xs font-mono">
                {callOutput}
              </pre>
            )}
          </CardContent>
        </Card>
      </div>
    </div>
  );
}
