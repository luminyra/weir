import Foundation
#if canImport(FoundationNetworking)
import FoundationNetworking
#endif
import Testing
import LuminyraWeir

private let base = URL(string: "https://gateway.test/api/")!

@Test func requestBinding() async throws {
    let client = try WeirClient(baseURL: base, accessToken: { "user" }, transport: { request in
        #expect(request.httpMethod == "GET")
        #expect(request.url?.absoluteString == base.absoluteString + "weir/v1/me/keys?after=a%20b&limit=2")
        #expect(request.value(forHTTPHeaderField: "Authorization") == "Bearer user")
        #expect(request.httpBody == nil)
        return (Data(#"{"keys":[]}"#.utf8), HTTPURLResponse(url: base, statusCode: 200, httpVersion: nil, headerFields: nil)!)
    })
    _ = try await client.keys(.init(after: "a b", limit: 2))
}

@Test func rejectsUnsafeCredentials() async throws {
    #expect(throws: Weir.ClientError.self) {
        _ = try WeirClient(baseURL: URL(string: "http://example.test/")!, accessToken: { nil })
    }
    for token in ["", "sk_x", "till_sk_x", "ward_sk_x", "parley_sk_x", "berth_enroll_x", "my-app_enroll_x", "Bearer bad", "x\r\ny"] {
        let client = try WeirClient(baseURL: base, accessToken: { token }, transport: { _ in
            Issue.record("Unexpected network call")
            throw CancellationError()
        })
        await #expect(throws: Weir.ClientError.self) {
            _ = try await client.keys(.init(after: "a b", limit: 2))
        }
    }
}

@Test func errorDetails() async throws {
    let client = try WeirClient(baseURL: base, accessToken: { "user" }, transport: { _ in
        let response = HTTPURLResponse(url: base, statusCode: 429, httpVersion: nil, headerFields: ["Retry-After": "7"])!
        return (Data(#"{"details":[{"reason":"RATE_LIMITED"}]}"#.utf8), response)
    })
    do {
        _ = try await client.keys(.init(after: "a b", limit: 2))
        Issue.record("Expected HTTP error")
    } catch let error as Weir.HTTPError {
        #expect(error.code == "RATE_LIMITED")
        #expect(error.status == 429)
        #expect(error.retryAfter == "7")
    }
}

@Test func keyCursorAndSpending() async throws {
    let client = try WeirClient(baseURL: base, accessToken: { "user" }, transport: { request in
        let json = switch request.url?.lastPathComponent {
        case "usage": #"{"from":"a","to":"b","rows":[],"total_cost":"0.000000001","total_requests":1}"#
        case "budgets": #"{"budgets":[]}"#
        default: #"{"keys":[],"next":"same"}"#
        }
        return (Data(json.utf8), HTTPURLResponse(url: base, statusCode: 200, httpVersion: nil, headerFields: nil)!)
    })
    var visits = 0
    await #expect(throws: Weir.ClientError.self) {
        try await client.visitKeyPages { _ in visits += 1; return true }
    }
    #expect(visits == 2)
    try await client.visitKeyPages { _ in false }
    let report = try await client.spending()
    #expect(report.usage.totalCost == "0.000000001")
    #expect(report.budgets.isEmpty)
}
