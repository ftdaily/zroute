"use client";

import React, { useCallback, useEffect, useState } from "react";
import { Plus, RefreshCw, Trash2 } from "lucide-react";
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
} from "@omniroute/ui-kit";
import { ComboItem, ComboStep, zrouteApi } from "@/lib/zrouteApi";

export default function CombosPage() {
  const [combos, setCombos] = useState<ComboItem[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  const [name, setName] = useState("");
  const [strategy, setStrategy] = useState("fallback");
  const [steps, setSteps] = useState<ComboStep[]>([{ provider: "openai", model: "gpt-4o-mini" }]);
  const [submitting, setSubmitting] = useState(false);

  const load = useCallback(async () => {
    setLoading(true);
    setError(null);
    try {
      const list = await zrouteApi.listCombos();
      setCombos(list);
    } catch (e) {
      setError(e instanceof Error ? e.message : "Failed to load combos");
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    load();
  }, [load]);

  const addStep = () => {
    setSteps((prev) => [...prev, { provider: "anthropic", model: "claude-3-5-sonnet-20241022" }]);
  };

  const updateStep = (idx: number, field: keyof ComboStep, value: string) => {
    setSteps((prev) => prev.map((s, i) => (i === idx ? { ...s, [field]: value } : s)));
  };

  const removeStep = (idx: number) => {
    setSteps((prev) => (prev.length > 1 ? prev.filter((_, i) => i !== idx) : prev));
  };

  const handleCreate = async (e: React.FormEvent) => {
    e.preventDefault();
    const cleanedSteps = steps.filter((s) => s.provider.trim() && s.model.trim());
    if (!name.trim() || cleanedSteps.length === 0) return;
    setSubmitting(true);
    setError(null);
    try {
      await zrouteApi.createCombo({ name: name.trim(), strategy, steps: cleanedSteps });
      setName("");
      setSteps([{ provider: "openai", model: "gpt-4o-mini" }]);
      await load();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to create combo");
    } finally {
      setSubmitting(false);
    }
  };

  const handleDelete = async (id: string) => {
    setError(null);
    try {
      await zrouteApi.deleteCombo(id);
      await load();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to delete combo");
    }
  };

  return (
    <div className="space-y-6">
      <div className="flex items-center justify-between">
        <div>
          <h1 className="text-2xl font-semibold tracking-tight">Combos</h1>
          <p className="text-sm text-[var(--ci-muted)]">
            Configure multi-step fallback chains across providers and models.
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
          <CardTitle>Create Fallback Combo</CardTitle>
          <CardDescription>
            Requests targeting a combo model name try each step in order until one succeeds.
          </CardDescription>
        </CardHeader>
        <CardContent>
          <form onSubmit={handleCreate} className="space-y-4">
            <div className="grid gap-4 md:grid-cols-2">
              <div className="space-y-1.5">
                <Label htmlFor="combo-name">Combo Name (Model Alias)</Label>
                <Input
                  id="combo-name"
                  placeholder="e.g. smart-fallback"
                  value={name}
                  onChange={(e) => setName(e.target.value)}
                  required
                />
              </div>
              <div className="space-y-1.5">
                <Label htmlFor="combo-strategy">Strategy</Label>
                <select
                  id="combo-strategy"
                  className="w-full h-9 rounded-md border border-[var(--ci-border)] bg-[var(--ci-surface)] px-3 text-sm"
                  value={strategy}
                  onChange={(e) => setStrategy(e.target.value)}
                >
                  <option value="fallback">fallback (ordered)</option>
                  <option value="round_robin">round_robin</option>
                </select>
              </div>
            </div>

            <div className="space-y-2">
              <div className="flex items-center justify-between">
                <Label>Fallback Steps</Label>
                <Button type="button" variant="outline" size="sm" onClick={addStep}>
                  <Plus className="w-3.5 h-3.5 mr-1" />
                  Add Step
                </Button>
              </div>
              <div className="space-y-2">
                {steps.map((step, idx) => (
                  <div key={idx} className="flex items-center gap-2">
                    <Badge variant="outline">#{idx + 1}</Badge>
                    <Input
                      placeholder="provider (e.g. openai)"
                      value={step.provider}
                      onChange={(e) => updateStep(idx, "provider", e.target.value)}
                    />
                    <Input
                      placeholder="model (e.g. gpt-4o-mini)"
                      value={step.model}
                      onChange={(e) => updateStep(idx, "model", e.target.value)}
                    />
                    <Button
                      type="button"
                      variant="ghost"
                      size="sm"
                      onClick={() => removeStep(idx)}
                      disabled={steps.length <= 1}
                    >
                      <Trash2 className="w-4 h-4" />
                    </Button>
                  </div>
                ))}
              </div>
            </div>

            <Button type="submit" disabled={submitting}>
              {submitting ? "Creating..." : "Create Combo"}
            </Button>
          </form>
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle>Configured Combos ({combos.length})</CardTitle>
        </CardHeader>
        <CardContent>
          {loading ? (
            <p className="text-sm text-[var(--ci-muted)]">Loading combos...</p>
          ) : combos.length === 0 ? (
            <p className="text-sm text-[var(--ci-muted)]">No combos configured yet.</p>
          ) : (
            <div className="space-y-3">
              {combos.map((c) => (
                <div
                  key={c.id}
                  className="flex flex-col md:flex-row md:items-center justify-between gap-3 rounded-lg border border-[var(--ci-border)] p-3"
                >
                  <div className="space-y-1">
                    <div className="flex items-center gap-2">
                      <span className="font-medium font-mono text-sm">{c.name}</span>
                      <Badge variant="secondary">{c.strategy || "fallback"}</Badge>
                    </div>
                    <div className="flex flex-wrap gap-1.5">
                      {(c.steps || []).map((s, idx) => (
                        <Badge key={idx} variant="outline" className="font-mono text-xs">
                          {idx + 1}. {s.provider}/{s.model}
                        </Badge>
                      ))}
                    </div>
                  </div>
                  <Button
                    variant="destructive"
                    size="sm"
                    onClick={() => handleDelete(c.id)}
                  >
                    <Trash2 className="w-4 h-4 mr-1" />
                    Delete
                  </Button>
                </div>
              ))}
            </div>
          )}
        </CardContent>
      </Card>
    </div>
  );
}
