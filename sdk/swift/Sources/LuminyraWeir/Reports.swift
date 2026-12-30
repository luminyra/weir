extension WeirClient {
    /// Return false from visit to stop fetching key metadata.
    public func visitKeyPages(_ query: Weir.KeyQuery = .init(),
                              visit: (Weir.Keys) async throws -> Bool) async throws {
        var next = query
        var seen = Set<String>()
        while true {
            try Task.checkCancellation()
            if let cursor = next.after, !cursor.isEmpty, !seen.insert(cursor).inserted {
                throw Weir.ClientError.invalidResponse
            }
            let page = try await keys(next)
            try Task.checkCancellation()
            guard try await visit(page), let cursor = page.next, !cursor.isEmpty else { return }
            next.after = cursor
        }
    }

    /// The query filters usage only. Budgets always reflect the current member.
    public func spending(_ query: Weir.UsageQuery = .init()) async throws
        -> (usage: Weir.Usage, budgets: [Weir.Budget]) {
        async let report = usage(query)
        async let limits = budgets()
        return try await (report, limits.budgets)
    }
}
