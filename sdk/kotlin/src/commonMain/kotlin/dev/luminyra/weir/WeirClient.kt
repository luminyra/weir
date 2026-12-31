package dev.luminyra.weir

import io.ktor.client.HttpClient
import kotlinx.coroutines.async
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.ensureActive

class WeirClient(
    baseUrl: String,
    accessToken: suspend () -> String?,
    httpClient: HttpClient = defaultHttpClient(),
) : WeirApi(baseUrl, accessToken, httpClient) {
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
