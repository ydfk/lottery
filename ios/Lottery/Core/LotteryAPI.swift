import Foundation

struct LoginPayload: Encodable { let username: String; let password: String }
struct RecognizePayload: Encodable { let uploadId: String; let ocrText: String? }
struct SettlementPayload: Encodable {
    let source: String
    let checkedAt: String?
    let ticketId: String?
    var correctedIssue: String? = nil
}

struct SettlementInfo: Codable, Sendable {
    let checkedAt: String
    let redNumbers: String
    let blueNumbers: String
    let changed: Bool
}

struct SettlementResult: Decodable, Sendable {
    let draw: DrawResult
    let ticket: Ticket?
    let ticketCount: Int
    let recommendationCount: Int
}

struct SyncPayload: Encodable { let issue: String }

struct TicketEntryPayload: Codable, Sendable {
    let redNumbers: String
    let blueNumbers: String
    let multiple: Int
    let isAdditional: Bool
}

struct TicketPayload: Encodable, Sendable {
    let lotteryCode: String
    let uploadId: String?
    let recommendationId: String?
    let issue: String
    let drawDate: String
    let purchasedAt: String
    let costAmount: Double
    let notes: String
    let entries: [TicketEntryPayload]
}

extension APIClient {
    func login(username: String, password: String) async throws -> AuthToken {
        let body = try jsonBody(LoginPayload(username: username, password: password))
        return try await request("auth/login", method: "POST", body: body, contentType: "application/json")
    }

    func passkeyRegistrationOptions() async throws -> PasskeyRegistrationOptions {
        try await request("auth/passkeys/registration/options", method: "POST")
    }

    func finishPasskeyRegistration(_ payload: PasskeyFinishPayload) async throws {
        let body = try jsonBody(payload)
        let _: PasskeyRegistrationResult = try await request(
            "auth/passkeys/registration/verify",
            method: "POST",
            body: body,
            contentType: "application/json"
        )
    }

    func passkeyLoginOptions() async throws -> PasskeyLoginOptions {
        try await request("auth/passkeys/login/options", method: "POST")
    }

    func finishPasskeyLogin(_ payload: PasskeyFinishPayload) async throws -> AuthToken {
        let body = try jsonBody(payload)
        return try await request(
            "auth/passkeys/login/verify",
            method: "POST",
            body: body,
            contentType: "application/json"
        )
    }

    func passkeys() async throws -> [PasskeyItem] {
        try await request("auth/passkeys")
    }

    func deletePasskey(id: String) async throws {
        let _: PasskeyDeleteResult = try await request("auth/passkeys/\(id)", method: "DELETE")
    }

    func profile() async throws -> UserProfile {
        try await request("auth/profile")
    }

    func dashboard(code: String? = nil) async throws -> DashboardData {
        let path = code.map { "lotteries/\($0)/dashboard" } ?? "lotteries/dashboard"
        return try await request(path)
    }

    func dashboardTrend(range: DashboardTrendRange) async throws -> DashboardTrend {
        try await request(
            "lotteries/dashboard/trend",
            query: [URLQueryItem(name: "range", value: range.rawValue)]
        )
    }

    func lotteryTypes() async throws -> [LotteryType] {
        try await request("lotteries/")
    }

    func recommendations(
        page: Int,
        lottery: String,
        status: String,
        sort: String,
        pendingFirst: Bool = false,
        pageSize: Int = 20
    ) async throws -> RecommendationPage {
        var query = [
            URLQueryItem(name: "page", value: String(page)),
            URLQueryItem(name: "pageSize", value: String(pageSize)),
            URLQueryItem(name: "sort", value: sort),
        ]
        if !lottery.isEmpty { query.append(URLQueryItem(name: "lotteryCode", value: lottery)) }
        if !status.isEmpty { query.append(URLQueryItem(name: "status", value: status)) }
        if pendingFirst { query.append(URLQueryItem(name: "pendingFirst", value: "true")) }
        return try await request("lotteries/recommendations", query: query)
    }

    func recommendation(code: String, id: String) async throws -> Recommendation {
        try await request("lotteries/\(code)/recommendations/\(id)")
    }

    func generateRecommendation(code: String) async throws -> Recommendation {
        try await request("lotteries/\(code)/recommendations/generate", method: "POST")
    }

    func recheckRecommendation(code: String, id: String) async throws -> Recommendation {
        try await request("lotteries/\(code)/recommendations/\(id)/recheck", method: "POST")
    }

    func deleteRecommendation(code: String, id: String) async throws -> DeleteResult {
        try await request("lotteries/\(code)/recommendations/\(id)", method: "DELETE")
    }

    func tickets(page: Int, lottery: String, status: String, sort: String, mismatchOnly: Bool = false) async throws -> TicketPage {
        var query = [
            URLQueryItem(name: "page", value: String(page)),
            URLQueryItem(name: "pageSize", value: "20"),
            URLQueryItem(name: "sort", value: sort),
        ]
        if !lottery.isEmpty { query.append(URLQueryItem(name: "lotteryCode", value: lottery)) }
        if !status.isEmpty { query.append(URLQueryItem(name: "status", value: status)) }
        if mismatchOnly { query.append(URLQueryItem(name: "mismatchOnly", value: "true")) }
        return try await request("lotteries/tickets/history", query: query)
    }

    func createTicket(_ payload: TicketPayload) async throws -> Ticket {
        let body = try jsonBody(payload)
        return try await request("lotteries/tickets", method: "POST", body: body, contentType: "application/json")
    }

    func updateTicket(id: String, payload: TicketPayload) async throws -> Ticket {
        let body = try jsonBody(payload)
        return try await request("lotteries/tickets/\(id)", method: "PUT", body: body, contentType: "application/json")
    }

    func recheckTicket(id: String) async throws -> Ticket {
        try await request("lotteries/tickets/\(id)/recheck", method: "POST")
    }

    func deleteTicket(id: String) async throws -> DeleteResult {
        try await request("lotteries/tickets/\(id)", method: "DELETE")
    }

    func uploadTicketImage(data: Data, filename: String) async throws -> TicketUpload {
        let multipart = multipartBody(parts: [
            MultipartPart(name: "image", filename: filename, mimeType: "image/jpeg", data: data),
        ])
        return try await request(
            "lotteries/tickets/upload-image",
            method: "POST",
            body: multipart.data,
            contentType: multipart.contentType
        )
    }

    func recognizeTicket(uploadId: String) async throws -> RecognitionDraft {
        let body = try jsonBody(RecognizePayload(uploadId: uploadId, ocrText: nil))
        return try await request(
            "lotteries/tickets/recognize",
            method: "POST",
            body: body,
            contentType: "application/json"
        )
    }

    func draws(_ options: DrawQuery) async throws -> DrawPage {
        var query = [
            URLQueryItem(name: "page", value: String(options.page)),
            URLQueryItem(name: "pageSize", value: String(options.pageSize)),
            URLQueryItem(name: "sort", value: options.sort),
        ]
        if !options.lotteryCode.isEmpty {
            query.append(URLQueryItem(name: "lotteryCode", value: options.lotteryCode))
        }
        if !options.issue.isEmpty { query.append(URLQueryItem(name: "issue", value: options.issue)) }
        if let status = options.verificationStatus {
            query.append(URLQueryItem(name: "verificationStatus", value: status.rawValue))
        }
        if !options.drawDate.isEmpty {
            query.append(URLQueryItem(name: "drawDate", value: options.drawDate))
        }
        return try await request("lotteries/draws/history", query: query)
    }

    func settleDraw(id: String, payload: SettlementPayload) async throws -> SettlementResult {
        let body = try jsonBody(payload)
        return try await request(
            "lotteries/draws/\(id)/settlement",
            method: "POST",
            body: body,
            contentType: "application/json"
        )
    }

    func verifyDraw(id: String, ticketId: String? = nil) async throws -> DrawResult {
        let query = ticketId.map { [URLQueryItem(name: "ticketId", value: $0)] } ?? []
        return try await request("lotteries/draws/\(id)/verify", method: "POST", query: query)
    }

    func syncDraw(code: String, issue: String) async throws -> SyncResult {
        let body = try jsonBody(SyncPayload(issue: issue))
        return try await request(
            "lotteries/\(code)/draws/sync",
            method: "POST",
            body: body,
            contentType: "application/json"
        )
    }

}

private struct PasskeyRegistrationResult: Decodable {
    let registered: Bool
}

private struct PasskeyDeleteResult: Decodable {
    let deleted: Bool
}
