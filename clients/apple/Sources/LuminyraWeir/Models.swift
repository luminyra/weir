extension Weir {
    public struct Member: Codable, Sendable {
        public var id: String
        public var name: String
        public var email: String?
        public var avatar: String?
        public var role: String
        public var disabled: Bool?
        public var maxConcurrency: Int?
        public var wardAppId: String?
        public var wardUserId: String?
        public var createdAt: String
        public var updatedAt: String

        public init(
            id: String,
            name: String,
            email: String? = nil,
            avatar: String? = nil,
            role: String,
            disabled: Bool? = nil,
            maxConcurrency: Int? = nil,
            wardAppId: String? = nil,
            wardUserId: String? = nil,
            createdAt: String,
            updatedAt: String
        ) {
            self.id = id
            self.name = name
            self.email = email
            self.avatar = avatar
            self.role = role
            self.disabled = disabled
            self.maxConcurrency = maxConcurrency
            self.wardAppId = wardAppId
            self.wardUserId = wardUserId
            self.createdAt = createdAt
            self.updatedAt = updatedAt
        }

        private enum CodingKeys: String, CodingKey {
            case id
            case name
            case email
            case avatar
            case role
            case disabled
            case maxConcurrency = "max_concurrency"
            case wardAppId = "ward_app_id"
            case wardUserId = "ward_user_id"
            case createdAt = "created_at"
            case updatedAt = "updated_at"
        }
    }

    public struct Key: Codable, Sendable {
        public var applicationId: String
        public var denyAll: Bool?
        public var disabled: Bool?
        public var id: String
        public var name: String?
        public var memberId: String
        public var projectId: String?
        public var admin: Bool?
        public var endUsers: Bool?
        public var allowed: [String]?
        public var rpm: Int?
        public var tpm: Int?
        public var maxConcurrency: Int?
        public var expiresAt: String?
        public var revokedAt: String?
        public var lastUsedAt: String?
        public var createdAt: String

        public init(
            applicationId: String,
            denyAll: Bool? = nil,
            disabled: Bool? = nil,
            id: String,
            name: String? = nil,
            memberId: String,
            projectId: String? = nil,
            admin: Bool? = nil,
            endUsers: Bool? = nil,
            allowed: [String]? = nil,
            rpm: Int? = nil,
            tpm: Int? = nil,
            maxConcurrency: Int? = nil,
            expiresAt: String? = nil,
            revokedAt: String? = nil,
            lastUsedAt: String? = nil,
            createdAt: String
        ) {
            self.applicationId = applicationId
            self.denyAll = denyAll
            self.disabled = disabled
            self.id = id
            self.name = name
            self.memberId = memberId
            self.projectId = projectId
            self.admin = admin
            self.endUsers = endUsers
            self.allowed = allowed
            self.rpm = rpm
            self.tpm = tpm
            self.maxConcurrency = maxConcurrency
            self.expiresAt = expiresAt
            self.revokedAt = revokedAt
            self.lastUsedAt = lastUsedAt
            self.createdAt = createdAt
        }

        private enum CodingKeys: String, CodingKey {
            case applicationId = "application_id"
            case denyAll = "deny_all"
            case disabled
            case id
            case name
            case memberId = "member_id"
            case projectId = "project_id"
            case admin
            case endUsers = "end_users"
            case allowed
            case rpm
            case tpm
            case maxConcurrency = "max_concurrency"
            case expiresAt = "expires_at"
            case revokedAt = "revoked_at"
            case lastUsedAt = "last_used_at"
            case createdAt = "created_at"
        }
    }

    public struct Identity: Codable, Sendable {
        public var issuer: String
        public var appId: String
        public var userId: String
        public var email: String?
        public var name: String?
        public var roles: [String]?
        public var organizationId: String?
        public var organizationRoles: [String]?

        public init(
            issuer: String,
            appId: String,
            userId: String,
            email: String? = nil,
            name: String? = nil,
            roles: [String]? = nil,
            organizationId: String? = nil,
            organizationRoles: [String]? = nil
        ) {
            self.issuer = issuer
            self.appId = appId
            self.userId = userId
            self.email = email
            self.name = name
            self.roles = roles
            self.organizationId = organizationId
            self.organizationRoles = organizationRoles
        }

        private enum CodingKeys: String, CodingKey {
            case issuer
            case appId = "app_id"
            case userId = "user_id"
            case email
            case name
            case roles
            case organizationId = "organization_id"
            case organizationRoles = "organization_roles"
        }
    }

    public struct UsageRow: Codable, Sendable {
        public var group: String
        public var name: String?
        public var split: String?
        public var splitName: String?
        public var requests: Int
        public var errors: Int
        public var inputTokens: Int
        public var cacheReadTokens: Int
        public var cacheWriteTokens: Int
        public var outputTokens: Int
        public var audioTokens: Int
        public var audioSeconds: Double
        public var characters: Int
        public var imageTokens: Int
        public var outputImages: Int
        public var webSearchCalls: Int
        public var cost: String
        public var estimatedCost: String
        public var unknownRequests: Int
        public var ttftP50Ms: Int
        public var durationP50Ms: Int
        public var durationP95Ms: Int

        public init(
            group: String,
            name: String? = nil,
            split: String? = nil,
            splitName: String? = nil,
            requests: Int,
            errors: Int,
            inputTokens: Int,
            cacheReadTokens: Int,
            cacheWriteTokens: Int,
            outputTokens: Int,
            audioTokens: Int,
            audioSeconds: Double,
            characters: Int,
            imageTokens: Int,
            outputImages: Int,
            webSearchCalls: Int,
            cost: String,
            estimatedCost: String,
            unknownRequests: Int,
            ttftP50Ms: Int,
            durationP50Ms: Int,
            durationP95Ms: Int
        ) {
            self.group = group
            self.name = name
            self.split = split
            self.splitName = splitName
            self.requests = requests
            self.errors = errors
            self.inputTokens = inputTokens
            self.cacheReadTokens = cacheReadTokens
            self.cacheWriteTokens = cacheWriteTokens
            self.outputTokens = outputTokens
            self.audioTokens = audioTokens
            self.audioSeconds = audioSeconds
            self.characters = characters
            self.imageTokens = imageTokens
            self.outputImages = outputImages
            self.webSearchCalls = webSearchCalls
            self.cost = cost
            self.estimatedCost = estimatedCost
            self.unknownRequests = unknownRequests
            self.ttftP50Ms = ttftP50Ms
            self.durationP50Ms = durationP50Ms
            self.durationP95Ms = durationP95Ms
        }

        private enum CodingKeys: String, CodingKey {
            case group
            case name
            case split
            case splitName = "split_name"
            case requests
            case errors
            case inputTokens = "input_tokens"
            case cacheReadTokens = "cache_read_tokens"
            case cacheWriteTokens = "cache_write_tokens"
            case outputTokens = "output_tokens"
            case audioTokens = "audio_tokens"
            case audioSeconds = "audio_seconds"
            case characters
            case imageTokens = "image_tokens"
            case outputImages = "output_images"
            case webSearchCalls = "web_search_calls"
            case cost
            case estimatedCost = "estimated_cost"
            case unknownRequests = "unknown_requests"
            case ttftP50Ms = "ttft_p50_ms"
            case durationP50Ms = "duration_p50_ms"
            case durationP95Ms = "duration_p95_ms"
        }
    }

    public struct KeyRequest: Codable, Sendable {
        public var name: String
        public var application: String?
        public var project: String?
        public var allowed: [String]?
        public var rpm: Int?
        public var tpm: Int?
        public var expiresAt: String?

        public init(
            name: String,
            application: String? = nil,
            project: String? = nil,
            allowed: [String]? = nil,
            rpm: Int? = nil,
            tpm: Int? = nil,
            expiresAt: String? = nil
        ) {
            self.name = name
            self.application = application
            self.project = project
            self.allowed = allowed
            self.rpm = rpm
            self.tpm = tpm
            self.expiresAt = expiresAt
        }

        private enum CodingKeys: String, CodingKey {
            case name
            case application
            case project
            case allowed
            case rpm
            case tpm
            case expiresAt = "expires_at"
        }
    }

    public struct UsageQuery: Codable, Sendable {
        public var from: String?
        public var to: String?
        public var by: String?
        public var split: String?
        public var application: String?
        public var project: String?
        public var session: String?
        public var endUser: String?
        public var after: String?
        public var limit: Int?

        public init(
            from: String? = nil,
            to: String? = nil,
            by: String? = nil,
            split: String? = nil,
            application: String? = nil,
            project: String? = nil,
            session: String? = nil,
            endUser: String? = nil,
            after: String? = nil,
            limit: Int? = nil
        ) {
            self.from = from
            self.to = to
            self.by = by
            self.split = split
            self.application = application
            self.project = project
            self.session = session
            self.endUser = endUser
            self.after = after
            self.limit = limit
        }

        private enum CodingKeys: String, CodingKey {
            case from
            case to
            case by
            case split
            case application
            case project
            case session
            case endUser = "end_user"
            case after
            case limit
        }
    }

    public struct Budget: Codable, Sendable {
        public var subject: String
        public var name: String?
        public var limits: [Limit]
        public var updatedAt: String?

        public init(
            subject: String,
            name: String? = nil,
            limits: [Limit],
            updatedAt: String? = nil
        ) {
            self.subject = subject
            self.name = name
            self.limits = limits
            self.updatedAt = updatedAt
        }

        private enum CodingKeys: String, CodingKey {
            case subject
            case name
            case limits
            case updatedAt = "updated_at"
        }
    }

    public struct Limit: Codable, Sendable {
        public var window: String
        public var max: String
        public var spent: String?
        public var reserved: String?

        public init(
            window: String,
            max: String,
            spent: String? = nil,
            reserved: String? = nil
        ) {
            self.window = window
            self.max = max
            self.spent = spent
            self.reserved = reserved
        }
    }

    public struct Profile: Codable, Sendable {
        public var name: String?
        public var email: String?
        public var avatar: String?

        public init(
            name: String? = nil,
            email: String? = nil,
            avatar: String? = nil
        ) {
            self.name = name
            self.email = email
            self.avatar = avatar
        }
    }

    public struct Me: Codable, Sendable {
        public var member: Member
        public var ward: Identity

        public init(
            member: Member,
            ward: Identity
        ) {
            self.member = member
            self.ward = ward
        }
    }

    public struct KeyQuery: Codable, Sendable {
        public var after: String?
        public var limit: Int?

        public init(
            after: String? = nil,
            limit: Int? = nil
        ) {
            self.after = after
            self.limit = limit
        }
    }

    public struct Keys: Codable, Sendable {
        public var keys: [Key]
        public var next: String?

        public init(
            keys: [Key],
            next: String? = nil
        ) {
            self.keys = keys
            self.next = next
        }
    }

    public struct KeyOptions: Codable, Sendable {
        public var models: [String]
        public var defaultRpm: Int
        public var defaultTpm: Int

        public init(
            models: [String],
            defaultRpm: Int,
            defaultTpm: Int
        ) {
            self.models = models
            self.defaultRpm = defaultRpm
            self.defaultTpm = defaultTpm
        }

        private enum CodingKeys: String, CodingKey {
            case models
            case defaultRpm = "default_rpm"
            case defaultTpm = "default_tpm"
        }
    }

    public struct CreatedKey: Codable, Sendable {
        public var key: String
        public var record: Key

        public init(
            key: String,
            record: Key
        ) {
            self.key = key
            self.record = record
        }
    }

    public struct Usage: Codable, Sendable {
        public var from: String
        public var to: String
        public var rows: [UsageRow]
        public var totalCost: String
        public var totalRequests: Int
        public var next: String?

        public init(
            from: String,
            to: String,
            rows: [UsageRow],
            totalCost: String,
            totalRequests: Int,
            next: String? = nil
        ) {
            self.from = from
            self.to = to
            self.rows = rows
            self.totalCost = totalCost
            self.totalRequests = totalRequests
            self.next = next
        }

        private enum CodingKeys: String, CodingKey {
            case from
            case to
            case rows
            case totalCost = "total_cost"
            case totalRequests = "total_requests"
            case next
        }
    }

    public struct Budgets: Codable, Sendable {
        public var budgets: [Budget]

        public init(
            budgets: [Budget]
        ) {
            self.budgets = budgets
        }
    }
}
