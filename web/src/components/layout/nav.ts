import { Bell, Blocks, Boxes, ChartColumn, Gauge, KeyRound, Network, LayoutDashboard, type LucideIcon, PiggyBank, Route, ScrollText, Server, ShieldCheck, Tags, UserRound, Users, WalletCards } from "lucide-react";

import type { LinkProps } from "@tanstack/react-router";

export interface NavItem {
  to: NonNullable<LinkProps["to"]>;
  label: "overview" | "usage" | "providers" | "accounts" | "proxies" | "routes" | "models" | "members" | "keys" | "applications" | "budgets" | "capacity" | "safety" | "mcp" | "alerts" | "audit" | "me";
  icon: LucideIcon;
}

export interface NavGroup {
  title?: "gateway" | "people" | "operations";
  items: NavItem[];
}

// nav lists what the signed-in key may see: the whole console for an
// admin key, its own account for any other.
export function nav(admin: boolean): NavGroup[] {
  if (!admin) return [{ items: [{ to: "/me", label: "me", icon: UserRound }] }];
  return [
    {
      items: [
        { to: "/", label: "overview", icon: LayoutDashboard },
        { to: "/usage", label: "usage", icon: ChartColumn },
      ],
    },
    {
      title: "gateway",
      items: [
        { to: "/providers", label: "providers", icon: Server },
        { to: "/accounts", label: "accounts", icon: WalletCards },
        { to: "/proxies", label: "proxies", icon: Network },
        { to: "/routes", label: "routes", icon: Route },
        { to: "/models", label: "models", icon: Tags },
      ],
    },
    {
      title: "people",
      items: [
        { to: "/members", label: "members", icon: Users },
        { to: "/keys", label: "keys", icon: KeyRound },
        { to: "/applications", label: "applications", icon: Boxes },
        { to: "/budgets", label: "budgets", icon: PiggyBank },
      ],
    },
    {
      title: "operations",
      items: [
        { to: "/capacity", label: "capacity", icon: Gauge },
        { to: "/safety", label: "safety", icon: ShieldCheck },
        { to: "/mcp", label: "mcp", icon: Blocks },
        { to: "/alerts", label: "alerts", icon: Bell },
        { to: "/audit", label: "audit", icon: ScrollText },
        { to: "/me", label: "me", icon: UserRound },
      ],
    },
  ];
}
