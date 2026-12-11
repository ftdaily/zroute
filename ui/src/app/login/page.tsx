"use client";

import React, { useState } from "react";
import { useRouter } from "next/navigation";
import { Button, Card, CardContent, CardDescription, CardHeader, CardTitle, Input, Label } from "@omniroute/ui-kit";
import { setAdminToken, setInferenceKey, zrouteApi } from "@/lib/zrouteApi";

export default function LoginPage() {
  const router = useRouter();
  const [adminToken, setAdmin] = useState("");
  const [infKey, setInf] = useState("");
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(false);

  async function onSubmit(e: React.FormEvent) {
    e.preventDefault();
    setError("");
    setLoading(true);
    try {
      await zrouteApi.validateAdminToken(adminToken);
      if (infKey.trim()) {
        await zrouteApi.validateInferenceKey(infKey);
      }
      setAdminToken(adminToken);
      setInferenceKey(infKey);
      router.push("/home");
    } catch (err) {
      setError(err instanceof Error ? err.message : "Authentication failed");
    } finally {
      setLoading(false);
    }
  }

  return (
    <div className="ci-theme min-h-screen flex items-center justify-center bg-[var(--ci-bg)] p-4">
      <Card className="w-full max-w-md">
        <CardHeader>
          <div className="flex items-center gap-2.5 mb-1">
            <img src="/omniroute-logo.svg" alt="ZRoute" className="w-7 h-7" />
            <CardTitle>Sign in to ZRoute</CardTitle>
          </div>
          <CardDescription>
            Authenticate with your ZRoute Admin Token (stored in browser sessionStorage only).
          </CardDescription>
        </CardHeader>
        <CardContent>
          <form onSubmit={onSubmit} className="space-y-4">
            <div className="space-y-1.5">
              <Label htmlFor="admin-token">Admin Token</Label>
              <Input
                id="admin-token"
                type="password"
                required
                placeholder="ZROUTE_ADMIN_TOKEN"
                value={adminToken}
                onChange={(e) => setAdmin(e.target.value)}
              />
            </div>
            <div className="space-y-1.5">
              <Label htmlFor="inf-key">Inference API Key (Optional — for Playground &amp; MCP)</Label>
              <Input
                id="inf-key"
                type="password"
                placeholder="zr_..."
                value={infKey}
                onChange={(e) => setInf(e.target.value)}
              />
            </div>
            {error && <div className="text-sm text-red-400">{error}</div>}
            <Button type="submit" className="w-full" disabled={loading}>
              {loading ? "Validating..." : "Sign in"}
            </Button>
          </form>
        </CardContent>
      </Card>
    </div>
  );
}
