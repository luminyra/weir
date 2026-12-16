import type { T } from "./lang";

export function routingReason(reason: string, t: T): string {
  const labels: Record<string, string> = {
    route_queue: t("Waited for upstream capacity", "等待上游容量"),
    route_queue_full: t("Route queue full", "路由队列已满"),
    route_queue_timeout: t("Route queue timed out", "路由排队超时"),
    disabled: t("Disabled", "已停用"),
    cooldown: t("Cooling down", "冷却中"),
    rate_limit_cooldown: t("Rate-limit cooldown", "限流冷却中"),
    quota_exhausted: t("Quota exhausted", "额度用尽"),
    outlier_ejected: t("Temporarily ejected", "已临时摘除"),
    credential_concurrency: t("Credentials at capacity", "上游凭据并发已满"),
    application_concurrency: t("Application at capacity", "应用并发已满"),
    member_concurrency: t("Member at capacity", "成员并发已满"),
    key_concurrency: t("Key at capacity", "Key 并发已满"),
    caller_concurrency_unavailable: t("Caller capacity check unavailable", "调用方容量检查不可用"),
    credential_concurrency_unavailable: t("Upstream capacity check unavailable", "上游容量检查不可用"),
    rate_limit: t("Upstream rate limit", "上游限流"),
    overloaded: t("Upstream overloaded", "上游过载"),
    authentication: t("Upstream authentication failed", "上游认证失败"),
    permission: t("Upstream denied access", "上游拒绝访问"),
    not_found: t("Upstream model or endpoint unavailable", "上游模型或接口找不到"),
    connection: t("Connection failed", "连接失败"),
    upstream_failure: t("Upstream request failed", "上游请求失败"),
    upstream_read: t("Upstream response interrupted", "上游响应中断"),
    upstream_response: t("Upstream response invalid", "上游响应无效"),
    stream: t("Stream interrupted", "流式响应中断"),
    untranslatable: t("Request translation failed", "请求转换失败"),
    unrewritable: t("Request rewrite failed", "请求改写失败"),
    credential: t("Credential could not be used", "凭据无法使用"),
    context_window: t("Context window exceeded", "超出上下文窗口"),
    provider_scope: t("Provider not granted to the application", "应用无该供应商权限"),
    budget: t("Budget exhausted", "预算已满"),
  };
  return labels[reason] ?? reason;
}
