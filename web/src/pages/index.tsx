import type { ReactNode } from "react";

import type { T } from "../lib/lang";
import type { Session } from "../lib/session";
import { Alerts } from "./Alerts";
import { Applications } from "./Applications";
import { Audit } from "./Audit";
import { Budgets } from "./Budgets";
import { Capacity } from "./Capacity";
import { Keys } from "./Keys";
import { Members } from "./Members";
import { Models } from "./Models";
import { Overview } from "./Overview";
import { Providers } from "./Providers";
import { Routes } from "./Routes";
import { SelfService } from "./SelfService";
import { Usage } from "./Usage";

export interface PageDef {
  path: string;
  label: string;
  group: string;
  render: (route: string) => ReactNode;
}

// pages lists what the signed-in key may see: the whole console for an
// admin key, and its own keys, usage and budgets for a member's.
export function pages(t: T, s: Session): PageDef[] {
  if (!s.admin) {
    return [{ path: "", label: t("My account", "我的账户"), group: "", render: () => <SelfService /> }];
  }
  const gw = t("Gateway", "网关");
  const people = t("People & access", "成员与访问");
  const ops = t("Operations", "运维");
  return [
    { path: "", label: t("Overview", "概览"), group: "", render: () => <Overview /> },
    { path: "usage", label: t("Usage", "用量"), group: "", render: () => <Usage /> },
    { path: "providers", label: t("Providers", "供应商"), group: gw, render: (r) => <Providers route={r} /> },
    { path: "routes", label: t("Routes", "路由"), group: gw, render: (r) => <Routes route={r} /> },
    { path: "models", label: t("Models & prices", "模型与价格"), group: gw, render: () => <Models /> },
    { path: "members", label: t("Members", "成员"), group: people, render: () => <Members /> },
    { path: "keys", label: t("Keys", "密钥"), group: people, render: () => <Keys /> },
    { path: "applications", label: t("Applications & projects", "应用与项目"), group: people, render: () => <Applications /> },
    { path: "budgets", label: t("Budgets", "预算"), group: people, render: () => <Budgets /> },
    { path: "capacity", label: t("Capacity & routing", "容量与切换"), group: ops, render: () => <Capacity /> },
    { path: "alerts", label: t("Alerts", "告警"), group: ops, render: () => <Alerts /> },
    { path: "audit", label: t("Audit log", "审计日志"), group: ops, render: () => <Audit /> },
    { path: "me", label: t("My account", "我的账户"), group: ops, render: () => <SelfService /> },
  ];
}
