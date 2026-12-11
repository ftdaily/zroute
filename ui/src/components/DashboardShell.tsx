"use client";

import React, { useEffect, useState } from "react";
import Link from "next/link";
import { usePathname, useRouter } from "next/navigation";
import {
  Activity,
  BarChart3,
  Cpu,
  Database,
  DollarSign,
  FileText,
  Gauge,
  Globe,
  Home,
  KeyRound,
  Layers,
  LogOut,
  Minimize2,
  Moon,
  Play,
  Server,
  Settings,
  Sun,
  Wrench,
} from "lucide-react";
import { Badge, Button, Input } from "@omniroute/ui-kit";
import { useTheme } from "./ThemeProvider";
import {
  clearSessionAuth,
  getAdminToken,
  getInferenceKey,
  setAdminToken,
  setInferenceKey,
  zrouteApi,
} from "@/lib/zrouteApi";

const NAV_GROUPS = [
  {
    label: "Overview",
    items: [
      { href: "/home", label: "Home", icon: Home },
      { href: "/dashboard/endpoint", label: "Endpoints", icon: Globe },
      { href: "/dashboard/health", label: "Health", icon: Activity },
    ],
  },
  {
    label: "Routing & Access",
    items: [
      { href: "/dashboard/providers", label: "Providers", icon: Server },
      { href: "/dashboard/api-manager", label: "API Manager", icon: KeyRound },
      { href: "/dashboard/combos", label: "Combos", icon: Layers },
      { href: "/dashboard/models", label: "Models", icon: Cpu },
      { href: "/dashboard/quota", label: "Quota & Limits", icon: Gauge },
    ],
  },
  {
    label: "Observability",
    items: [
      { href: "/dashboard/logs", label: "Call Logs", icon: FileText },
      { href: "/dashboard/analytics", label: "Analytics", icon: BarChart3 },
      { href: "/dashboard/costs", label: "Costs", icon: DollarSign },
    ],
  },
  {
    label: "Optimization & Tools",
    items: [
      { href: "/dashboard/compression", label: "Compression", icon: Minimize2 },
      { href: "/dashboard/cache", label: "Cache", icon: Database },
      { href: "/dashboard/mcp", label: "MCP (44 Tools)", icon: Wrench },
      { href: "/dashboard/playground", label: "Playground", icon: Play },
      { href: "/dashboard/settings", label: "Settings", icon: Settings },
    ],
  },
];

export function DashboardShell({ children }: { children: React.ReactNode }) {
  const pathname = usePathname();
  const router = useRouter();
  const { theme, setTheme } = useTheme();
  const [adminToken, setAdminState] = useState("");
  const [infKey, setInfState] = useState("");
  const [health, setHealth] = useState<{ status: string; version: string } | null>(null);

  useEffect(() => {
    const t = getAdminToken();
    const k = getInferenceKey();
    setAdminState(t);
    setInfState(k);
    if (!t && pathname !== "/login") {
      router.replace("/login");
    }
    zrouteApi.health().then(setHealth).catch(() => setHealth({ status: "offline", version: "?" }));
  }, [pathname, router]);

  return (
    <div className="ci-theme min-h-screen flex bg-[var(--ci-bg)] text-[var(--ci-fg)]">
      <aside className="w-64 shrink-0 border-r border-[var(--ci-border)] bg-[var(--ci-surface)] flex flex-col">
        <div className="px-4 py-4 border-b border-[var(--ci-border)] flex items-center justify-between">
          <Link href="/home" className="flex items-center gap-2.5 font-semibold tracking-tight">
            <img src="/omniroute-logo.svg" alt="ZRoute" className="w-6 h-6" />
            <span>ZRoute</span>
          </Link>
          <Badge tone={health?.status === "ok" ? "success" : "warning"} size="sm">
            {health?.status || "..."}
          </Badge>
        </div>

        <nav className="flex-1 overflow-y-auto p-3 space-y-5">
          {NAV_GROUPS.map((group) => (
            <div key={group.label}>
              <div className="px-2 mb-1.5 text-[11px] font-medium uppercase tracking-wider text-[var(--ci-fg-muted)]">
                {group.label}
              </div>
              <div className="space-y-0.5">
                {group.items.map((item) => {
                  const Icon = item.icon;
                  const active = pathname === item.href || pathname?.startsWith(item.href + "/");
                  return (
                    <Link
                      key={item.href}
                      href={item.href}
                      className={`flex items-center gap-2.5 px-2.5 py-1.5 rounded-md text-sm transition-colors ${
                        active
                          ? "bg-[var(--ci-accent-soft)] text-[var(--ci-accent)] font-medium"
                          : "text-[var(--ci-fg-muted)] hover:text-[var(--ci-fg)] hover:bg-[var(--ci-surface-2)]"
                      }`}
                    >
                      <Icon className="w-4 h-4 shrink-0" />
                      <span>{item.label}</span>
                    </Link>
                  );
                })}
              </div>
            </div>
          ))}
        </nav>

        <div className="p-3 border-t border-[var(--ci-border)] text-xs text-[var(--ci-fg-muted)] flex items-center justify-between">
          <span>v{health?.version || "0.1.1"}</span>
          <button
            type="button"
            onClick={() => {
              clearSessionAuth();
              router.push("/login");
            }}
            className="inline-flex items-center gap-1 hover:text-[var(--ci-fg)]"
          >
            <LogOut className="w-3.5 h-3.5" />
            Sign out
          </button>
        </div>
      </aside>

      <div className="flex-1 flex flex-col min-w-0">
        <header className="h-14 border-b border-[var(--ci-border)] bg-[var(--ci-surface)] px-5 flex items-center justify-between gap-4">
          <div className="text-sm font-medium truncate">
            {NAV_GROUPS.flatMap((g) => g.items).find(
              (i) => pathname === i.href || pathname?.startsWith(i.href + "/")
            )?.label || "Dashboard"}
          </div>
          <div className="flex items-center gap-2">
            <Input
              type="password"
              size="sm"
              placeholder="Admin token"
              value={adminToken}
              onChange={(e) => {
                setAdminState(e.target.value);
                setAdminToken(e.target.value);
              }}
              className="w-44"
            />
            <Input
              type="password"
              size="sm"
              placeholder="Inference key (zr_...)"
              value={infKey}
              onChange={(e) => {
                setInfState(e.target.value);
                setInferenceKey(e.target.value);
              }}
              className="w-44"
            />
            <Button
              variant="outline"
              size="sm"
              onClick={() => setTheme(theme === "dark" ? "light" : "dark")}
              title="Toggle theme"
            >
              {theme === "dark" ? <Sun className="w-4 h-4" /> : <Moon className="w-4 h-4" />}
            </Button>
          </div>
        </header>

        <main className="flex-1 p-6 overflow-y-auto">{children}</main>
      </div>
    </div>
  );
}
