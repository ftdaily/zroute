"use client";

import React, { useState } from "react";
import { Play } from "lucide-react";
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

type EndpointType = "/v1/chat/completions" | "/v1/messages" | "/v1/responses";

export default function PlaygroundPage() {
  const [endpoint, setEndpoint] = useState<EndpointType>("/v1/chat/completions");
  const [model, setModel] = useState("gpt-4o-mini");
  const [prompt, setPrompt] = useState("Reply with a single short sentence confirming ZRoute routing works.");
  const [engine, setEngine] = useState("");
  const [profile, setProfile] = useState("adaptive_safe");
  const [sessionId, setSessionId] = useState("");
  const [running, setRunning] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [result, setResult] = useState<{
    status: number;
    outcome: string | null;
    recoveryRef: string | null;
    body: unknown;
  } | null>(null);

  const buildBody = (): Record<string, unknown> => {
    if (endpoint === "/v1/messages") {
      return {
        model,
        max_tokens: 256,
        messages: [{ role: "user", content: prompt }],
      };
    }
    if (endpoint === "/v1/responses") {
      return {
        model,
        input: prompt,
      };
    }
    return {
      model,
      messages: [{ role: "user", content: prompt }],
    };
  };

  const handleRun = async (e: React.FormEvent) => {
    e.preventDefault();
    setRunning(true);
    setError(null);
    try {
      const res = await zrouteApi.invokeInference({
        endpoint,
        body: buildBody(),
        engine: engine || undefined,
        profile: profile || undefined,
        sessionId: sessionId || undefined,
      });
      setResult(res);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Inference request failed");
    } finally {
      setRunning(false);
    }
  };

  return (
    <div className="space-y-6">
      <div>
        <h1 className="text-2xl font-semibold tracking-tight">Playground</h1>
        <p className="text-sm text-[var(--ci-muted)]">
          Test /v1/chat/completions, /v1/messages, and /v1/responses with compression headers and recovery metadata.
        </p>
      </div>

      {error && (
        <div className="rounded-lg border border-red-500/30 bg-red-500/10 px-4 py-2 text-sm text-red-500">
          {error}
        </div>
      )}

      <Card>
        <CardHeader>
          <CardTitle>Request Builder</CardTitle>
          <CardDescription>
            Requires an Inference Key in the top bar. Sends X-ZRoute-Compression-* headers when selected.
          </CardDescription>
        </CardHeader>
        <CardContent>
          <form onSubmit={handleRun} className="space-y-4">
            <div className="grid gap-4 md:grid-cols-3">
              <div className="space-y-1.5">
                <Label htmlFor="pg-endpoint">Endpoint</Label>
                <select
                  id="pg-endpoint"
                  className="w-full h-9 rounded-md border border-[var(--ci-border)] bg-[var(--ci-surface)] px-3 text-sm"
                  value={endpoint}
                  onChange={(e) => setEndpoint(e.target.value as EndpointType)}
                >
                  <option value="/v1/chat/completions">/v1/chat/completions (OpenAI)</option>
                  <option value="/v1/messages">/v1/messages (Anthropic)</option>
                  <option value="/v1/responses">/v1/responses (Responses API)</option>
                </select>
              </div>
              <div className="space-y-1.5">
                <Label htmlFor="pg-model">Model or Combo</Label>
                <Input
                  id="pg-model"
                  value={model}
                  onChange={(e) => setModel(e.target.value)}
                  required
                />
              </div>
              <div className="space-y-1.5">
                <Label htmlFor="pg-session">Session ID (optional, for recovery)</Label>
                <Input
                  id="pg-session"
                  placeholder="sess-local-1"
                  value={sessionId}
                  onChange={(e) => setSessionId(e.target.value)}
                />
              </div>
            </div>

            <div className="grid gap-4 md:grid-cols-2">
              <div className="space-y-1.5">
                <Label htmlFor="pg-engine">X-ZRoute-Compression-Engine</Label>
                <select
                  id="pg-engine"
                  className="w-full h-9 rounded-md border border-[var(--ci-border)] bg-[var(--ci-surface)] px-3 text-sm"
                  value={engine}
                  onChange={(e) => setEngine(e.target.value)}
                >
                  <option value="">(default / none)</option>
                  <option value="off">off</option>
                  <option value="lite">lite</option>
                  <option value="tool-schema">tool-schema</option>
                  <option value="session-dedup">session-dedup</option>
                  <option value="headroom">headroom</option>
                  <option value="rtk">rtk</option>
                  <option value="caveman">caveman (trim2)</option>
                </select>
              </div>
              <div className="space-y-1.5">
                <Label htmlFor="pg-profile">X-ZRoute-Compression-Profile</Label>
                <select
                  id="pg-profile"
                  className="w-full h-9 rounded-md border border-[var(--ci-border)] bg-[var(--ci-surface)] px-3 text-sm"
                  value={profile}
                  onChange={(e) => setProfile(e.target.value)}
                >
                  <option value="adaptive_safe">adaptive_safe</option>
                  <option value="balanced">balanced</option>
                  <option value="aggressive">aggressive</option>
                </select>
              </div>
            </div>

            <div className="space-y-1.5">
              <Label htmlFor="pg-prompt">Prompt</Label>
              <Textarea
                id="pg-prompt"
                rows={4}
                value={prompt}
                onChange={(e) => setPrompt(e.target.value)}
              />
            </div>

            <Button type="submit" disabled={running}>
              <Play className="w-4 h-4 mr-1.5" />
              {running ? "Sending..." : "Send Request"}
            </Button>
          </form>
        </CardContent>
      </Card>

      {result && (
        <Card>
          <CardHeader>
            <CardTitle className="flex flex-wrap items-center gap-2">
              <span>Response</span>
              <Badge variant={result.status < 400 ? "default" : "destructive"}>
                HTTP {result.status}
              </Badge>
              <Badge variant="outline">
                Outcome: {result.outcome || "none"}
              </Badge>
              {result.recoveryRef && (
                <Badge variant="secondary">Recovery-Ref: {result.recoveryRef}</Badge>
              )}
            </CardTitle>
          </CardHeader>
          <CardContent>
            <pre className="max-h-96 overflow-auto rounded-lg bg-black/5 dark:bg-white/5 p-3 text-xs font-mono">
              {typeof result.body === "string"
                ? result.body
                : JSON.stringify(result.body, null, 2)}
            </pre>
          </CardContent>
        </Card>
      )}
    </div>
  );
}
