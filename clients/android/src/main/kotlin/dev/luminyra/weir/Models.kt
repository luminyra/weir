package dev.luminyra.weir

import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import kotlinx.serialization.json.*

@Serializable
data class WeirMember(
    val id: String,
    val name: String,
    val email: String? = null,
    val avatar: String? = null,
    val role: String,
    val disabled: Boolean? = null,
    @SerialName("max_concurrency") val maxConcurrency: Long? = null,
    @SerialName("ward_app_id") val wardAppId: String? = null,
    @SerialName("ward_user_id") val wardUserId: String? = null,
    @SerialName("created_at") val createdAt: String,
    @SerialName("updated_at") val updatedAt: String,
) {
    override fun toString(): String = "WeirMember([redacted])"
}

@Serializable
data class WeirKey(
    @SerialName("application_id") val applicationId: String,
    @SerialName("deny_all") val denyAll: Boolean? = null,
    val disabled: Boolean? = null,
    val id: String,
    val name: String? = null,
    @SerialName("member_id") val memberId: String,
    @SerialName("project_id") val projectId: String? = null,
    val admin: Boolean? = null,
    @SerialName("end_users") val endUsers: Boolean? = null,
    val allowed: List<String>? = null,
    val rpm: Long? = null,
    val tpm: Long? = null,
    @SerialName("max_concurrency") val maxConcurrency: Long? = null,
    @SerialName("expires_at") val expiresAt: String? = null,
    @SerialName("revoked_at") val revokedAt: String? = null,
    @SerialName("last_used_at") val lastUsedAt: String? = null,
    @SerialName("created_at") val createdAt: String,
) {
    override fun toString(): String = "WeirKey([redacted])"
}

@Serializable
data class WeirIdentity(
    val issuer: String,
    @SerialName("app_id") val appId: String,
    @SerialName("user_id") val userId: String,
    val email: String? = null,
    val name: String? = null,
    val roles: List<String>? = null,
    @SerialName("organization_id") val organizationId: String? = null,
    @SerialName("organization_roles") val organizationRoles: List<String>? = null,
) {
    override fun toString(): String = "WeirIdentity([redacted])"
}

@Serializable
data class WeirUsageRow(
    val group: String,
    val name: String? = null,
    val split: String? = null,
    @SerialName("split_name") val splitName: String? = null,
    val requests: Long,
    val errors: Long,
    @SerialName("input_tokens") val inputTokens: Long,
    @SerialName("cache_read_tokens") val cacheReadTokens: Long,
    @SerialName("cache_write_tokens") val cacheWriteTokens: Long,
    @SerialName("output_tokens") val outputTokens: Long,
    @SerialName("audio_tokens") val audioTokens: Long,
    @SerialName("audio_seconds") val audioSeconds: Long,
    val characters: Long,
    @SerialName("image_tokens") val imageTokens: Long,
    @SerialName("output_images") val outputImages: Long,
    @SerialName("web_search_calls") val webSearchCalls: Long,
    val cost: String,
    @SerialName("estimated_cost") val estimatedCost: String,
    @SerialName("unknown_requests") val unknownRequests: Long,
    @SerialName("ttft_p50_ms") val ttftP50Ms: Long,
    @SerialName("duration_p50_ms") val durationP50Ms: Long,
    @SerialName("duration_p95_ms") val durationP95Ms: Long,
) {
    override fun toString(): String = "WeirUsageRow([redacted])"
}

@Serializable
data class WeirKeyRequest(
    val name: String,
    val application: String? = null,
    val project: String? = null,
    val allowed: List<String>? = null,
    val rpm: Long? = null,
    val tpm: Long? = null,
    @SerialName("expires_at") val expiresAt: String? = null,
) {
    override fun toString(): String = "WeirKeyRequest([redacted])"
}

@Serializable
data class WeirUsageQuery(
    val from: String? = null,
    val to: String? = null,
    val by: String? = null,
    val split: String? = null,
    val project: String? = null,
    val session: String? = null,
) {
    override fun toString(): String = "WeirUsageQuery([redacted])"
}

@Serializable
data class WeirBudget(
    val subject: String,
    val name: String? = null,
    val limits: List<WeirBudgetLimit> = emptyList(),
    @SerialName("updated_at") val updatedAt: String? = null,
) {
    override fun toString(): String = "WeirBudget([redacted])"
}

@Serializable
data class WeirBudgetLimit(
    val window: String,
    val max: String,
    val spent: String? = null,
    val reserved: String? = null,
) {
    override fun toString(): String = "WeirBudgetLimit([redacted])"
}

@Serializable
data class WeirProfile(
    val name: String? = null,
    val email: String? = null,
    val avatar: String? = null,
) {
    override fun toString(): String = "WeirProfile([redacted])"
}

@Serializable
data class WeirAccount(
    val member: WeirMember,
    val ward: WeirIdentity,
) {
    override fun toString(): String = "WeirAccount([redacted])"
}

@Serializable
data class WeirKeys(
    val keys: List<WeirKey> = emptyList(),
    val next: String? = null,
) {
    override fun toString(): String = "WeirKeys([redacted])"
}

@Serializable
data class WeirKeyOptions(
    val models: List<String> = emptyList(),
    @SerialName("default_rpm") val defaultRpm: Long,
    @SerialName("default_tpm") val defaultTpm: Long,
) {
    override fun toString(): String = "WeirKeyOptions([redacted])"
}

@Serializable
data class WeirIssuedKey(
    val key: String,
    val record: WeirKey,
) {
    override fun toString(): String = "WeirIssuedKey([redacted])"
}

@Serializable
data class WeirUsage(
    val from: String,
    val to: String,
    val rows: List<WeirUsageRow> = emptyList(),
    @SerialName("total_cost") val totalCost: String,
    @SerialName("total_requests") val totalRequests: Long,
    val next: String? = null,
) {
    override fun toString(): String = "WeirUsage([redacted])"
}

@Serializable
data class WeirBudgets(
    val budgets: List<WeirBudget> = emptyList(),
) {
    override fun toString(): String = "WeirBudgets([redacted])"
}
