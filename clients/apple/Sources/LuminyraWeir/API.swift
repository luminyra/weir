extension WeirClient {
    public func me() async throws -> Weir.Me {
        try await request("GET", "/weir/v1/me")
    }

    public func updateMe(_ profile: Weir.Profile) async throws -> Weir.Member {
        try await request("PATCH", "/weir/v1/me", profile)
    }

    public func keys(_ query: Weir.KeyQuery = .init()) async throws -> Weir.Keys {
        try await request("GET", "/weir/v1/me/keys", query)
    }

    public func keyOptions() async throws -> Weir.KeyOptions {
        try await request("GET", "/weir/v1/me/key-options")
    }

    /// Show the secret to its owner once. Never log or cache this response.
    public func createKey(_ input: Weir.KeyRequest) async throws -> Weir.CreatedKey {
        try await request("POST", "/weir/v1/me/keys", input)
    }

    public func revokeKey(id: String) async throws -> Weir.Key {
        try await request("DELETE", "/weir/v1/me/keys/\(segment(id))")
    }

    public func usage(_ query: Weir.UsageQuery = .init()) async throws -> Weir.Usage {
        try await request("GET", "/weir/v1/me/usage", query)
    }

    public func budgets() async throws -> Weir.Budgets {
        try await request("GET", "/weir/v1/me/budgets")
    }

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
