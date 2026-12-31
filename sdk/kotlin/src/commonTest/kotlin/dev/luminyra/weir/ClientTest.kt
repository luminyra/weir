package dev.luminyra.weir

import kotlin.test.*
import kotlinx.coroutines.runBlocking

class ClientTest {
    private val base = "https://api.test/gateway"

    @Test fun rejectServiceCredentialsBeforeTransport() = runBlocking {
        val client = mock { error("Unexpected transport call") }
        for (token in listOf("sk_test", "ward_sk_test", "till_sk_test", "parley_sk_test", "berth_enroll_x", "my-app_enroll_x", "mk_bad", "a b")) {
            val http = ServiceHttp(base, { token }, client)
            assertFailsWith<IllegalArgumentException> { http.request<Unit>("GET", "/test") }
        }
    }

    @Test fun readErrorDetailsAndBackoff() = runBlocking {
        val client = mock {
            Reply("""{"message":"slow","details":[{"reason":"LIMIT"}]}""", 429, "Retry-After" to "10")
        }
        val http = ServiceHttp(base, { "user" }, client)
        val error = assertFailsWith<HttpError> { http.request<Unit>("GET", "/test") }
        assertEquals(429, error.status)
        assertEquals("LIMIT", error.code)
        assertEquals("10", error.retryAfter)
    }

    @Test fun selfServicePaginationAndOnceOnlyKey() = runBlocking {
        val requests = mutableListOf<Sent>()
        val client = WeirClient(base, { "user" }, mock {
            requests += it
            if (it.method == "GET") Reply("""{"keys":[],"next":"next"}""")
            else Reply("""{"key":"private","record":{"id":"k","application_id":"a","member_id":"m","created_at":"t"}}""")
        })
        assertEquals("next", client.keys("a+b", 10).next)
        assertEquals("a+b", requests.first().url.parameters["after"])
        assertEquals("/gateway/weir/v1/me/keys", requests.first().url.encodedPath)
        val key = client.createKey(WeirKeyRequest("device"))
        assertEquals("private", key.key)
        assertFalse(key.toString().contains("private"))
    }

    @Test fun keyCursorAndSpending() = runBlocking {
        val client = WeirClient(base, { "user" }, mock {
            when (it.url.rawSegments.last()) {
                "keys" -> Reply("""{"keys":[],"next":"same"}""")
                "usage" -> Reply("""{"from":"a","to":"b","rows":[],"total_cost":"0.000000001","total_requests":1}""")
                "budgets" -> Reply("""{"budgets":[]}""")
                else -> error("Unexpected request")
            }
        })
        var visits = 0
        assertFailsWith<IllegalStateException> { client.visitKeyPages { visits++; true } }
        assertEquals(2, visits)
        client.visitKeyPages { false }
        val report = client.spending()
        assertEquals("0.000000001", report.usage.totalCost)
        assertTrue(report.budgets.isEmpty())
    }
}
