"use client";

import React from "react";
import {
  Badge,
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@omniroute/ui-kit";

const ENDPOINTS = [
  { method: "POST", path: "/v1/chat/completions", desc: "OpenAI-compatible chat completions (stream & non-stream)" },
  { method: "POST", path: "/v1/messages", desc: "Anthropic & Claude-Code-compatible messages API" },
  { method: "POST", path: "/v1/responses", desc: "OpenAI Responses API with reasoning & item continuity" },
  { method: "GET", path: "/v1/models", desc: "List models permitted for the bearer Inference Key" },
  { method: "POST", path: "/api/mcp/stream", desc: "MCP Streamable HTTP JSON-RPC 2.0 (44 KEEP tools)" },
  { method: "GET", path: "/api/mcp/sse", desc: "MCP SSE transport endpoint" },
  { method: "GET", path: "/api/health", desc: "Gateway liveness and version check" },
];

export default function EndpointPage() {
  return (
    <div className="space-y-6">
      <div>
        <h1 className="text-2xl font-semibold tracking-tight">Endpoints</h1>
        <p className="text-sm text-[var(--ci-muted)]">
          Contracted HTTP and MCP endpoints served by the ZRoute Go gateway.
        </p>
      </div>

      <Card>
        <CardHeader>
          <CardTitle>Gateway Base Routes</CardTitle>
          <CardDescription>
            Requests from this UI are proxied to the local Go gateway via Next.js rewrites.
          </CardDescription>
        </CardHeader>
        <CardContent className="space-y-2.5">
          {ENDPOINTS.map((ep) => (
            <div
              key={`${ep.method}-${ep.path}`}
              className="flex flex-col md:flex-row md:items-center justify-between gap-2 rounded-lg border border-[var(--ci-border)] px-3 py-2.5"
            >
              <div className="flex items-center gap-2.5">
                <Badge variant="outline" className="font-mono">
                  {ep.method}
                </Badge>
                <span className="font-mono text-sm font-medium">{ep.path}</span>
              </div>
              <span className="text-xs text-[var(--ci-muted)]">{ep.desc}</span>
            </div>
          ))}
        </CardContent>
      </Card>
    </div>
  );
}
