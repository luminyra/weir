package dev.luminyra.weir

import kotlin.test.*
import kotlinx.coroutines.runBlocking
import okhttp3.*
import okhttp3.ResponseBody.Companion.toResponseBody

class ClientTest {
    private val base = "https://api.test/gateway"
    private fun mock(handler: (Request) -> Response) = OkHttpClient.Builder()
        .addInterceptor { handler(it.request()) }.build()

    private fun Request.reply(json: String = "{}", status: Int = 200) = Response.Builder()
        .request(this).protocol(Protocol.HTTP_1_1).code(status).message("test")
        .body(json.toResponseBody()).build()

    @Test fun rejectServiceCredentialsBeforeTransport() = runBlocking {
        val client = mock { error("Unexpected transport call") }
        for (token in listOf("sk_test", "ward_sk_test", "till_sk_test", "parley_sk_test", "berth_enroll_x", "my-app_enroll_x", "mk_bad", "a b")) {
            val http = ServiceHttp(base, { token }, client)
            assertFailsWith<IllegalArgumentException> { http.request<Unit>("GET", "/test") }
        }
    }

    @Test fun readErrorDetailsAndBackoff() = runBlocking {
        val client = mock {
            it.reply("""{"message":"slow","details":[{"reason":"LIMIT"}]}""", 429)
                .newBuilder().header("Retry-After", "10").build()
        }
        val http = ServiceHttp(base, { "user" }, client)
        val error = assertFailsWith<HttpError> { http.request<Unit>("GET", "/test") }
        assertEquals(429, error.status)
        assertEquals("LIMIT", error.code)
        assertEquals("10", error.retryAfter)
    }

    @Test fun selfServicePaginationAndOnceOnlyKey() = runBlocking {
        val requests = mutableListOf<Request>()
        val client = WeirClient(base, { "user" }, mock {
            requests += it
            if (it.method == "GET") it.reply("""{"keys":[],"next":"next"}""")
            else it.reply("""{"key":"private","record":{"id":"k","application_id":"a","member_id":"m","created_at":"t"}}""")
        })
        assertEquals("next", client.keys("a+b", 10).next)
        assertEquals("a+b", requests.first().url.queryParameter("after"))
        assertEquals("/gateway/weir/v1/me/keys", requests.first().url.encodedPath)
        val key = client.createKey(WeirKeyRequest("device"))
        assertEquals("private", key.key)
        assertFalse(key.toString().contains("private"))
    }

    @Test fun keyCursorAndSpending() = runBlocking {
        val client = WeirClient(base, { "user" }, mock {
            when (it.url.pathSegments.last()) {
                "keys" -> it.reply("""{"keys":[],"next":"same"}""")
                "usage" -> it.reply("""{"from":"a","to":"b","rows":[],"total_cost":"0.000000001","total_requests":1}""")
                "budgets" -> it.reply("""{"budgets":[]}""")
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
