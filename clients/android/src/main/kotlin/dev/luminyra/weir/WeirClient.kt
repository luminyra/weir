package dev.luminyra.weir

import kotlinx.coroutines.async
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.ensureActive
import kotlinx.serialization.json.*
import okhttp3.OkHttpClient

class WeirClient(
    baseUrl: String,
    accessToken: suspend () -> String?,
    httpClient: OkHttpClient = OkHttpClient(),
) {
    private val http = ServiceHttp(baseUrl, accessToken, httpClient)
    private val path = "/weir/v1/me"

    suspend fun me(): WeirAccount = http.request("GET", path)

    suspend fun updateMe(profile: WeirProfile): WeirMember =
        http.request("PATCH", path, json(profile))

    suspend fun keys(after: String? = null, limit: Int? = null): WeirKeys =
        http.request("GET", "$path/keys", buildJsonObject { put("after", after); put("limit", limit) })

    suspend fun keyOptions(): WeirKeyOptions = http.request("GET", "$path/key-options")

    /** Show the returned key to its owner once. Do not log or persist it. */
    suspend fun createKey(input: WeirKeyRequest): WeirIssuedKey =
        http.request("POST", "$path/keys", json(input))

    suspend fun revokeKey(id: String): WeirKey =
        http.request("DELETE", "$path/keys/" + segment(id))

    suspend fun usage(query: WeirUsageQuery = WeirUsageQuery()): WeirUsage =
        http.request("GET", "$path/usage", json(query))

    suspend fun budgets(): WeirBudgets = http.request("GET", "$path/budgets")

    /** Return false from visit to stop fetching key metadata. */
    suspend fun visitKeyPages(after: String? = null, limit: Int? = null, visit: suspend (WeirKeys) -> Boolean) {
        val seen = mutableSetOf<String>()
        var cursor = after
        do {
            currentCoroutineContext().ensureActive()
            check(cursor.isNullOrEmpty() || seen.add(cursor)) { "Repeated key cursor" }
            val page = keys(cursor, limit)
            currentCoroutineContext().ensureActive()
            if (!visit(page)) return
            cursor = page.next
        } while (!cursor.isNullOrEmpty())
    }

    /** The query filters usage only. Budgets always reflect the current member. */
    suspend fun spending(query: WeirUsageQuery = WeirUsageQuery()): WeirSpending = coroutineScope {
        val report = async { usage(query) }
        val limits = budgets()
        WeirSpending(report.await(), limits.budgets)
    }
}

class WeirSpending(val usage: WeirUsage, val budgets: List<WeirBudget>)
