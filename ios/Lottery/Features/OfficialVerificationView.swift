import SwiftUI

struct OfficialDraw: Codable, Sendable {
    struct Prize: Codable, Sendable {
        let winnerCount: Int
        let singleBonus: Double
    }

    var supplementedPrizes: [String]?
    var isSupplemented: Bool { !refreshFailed && supplementedPrizes?.isEmpty == false }
    var orderedPrizeNames: [String] {
        let levels = Array("一二三四五六七八九")
        func rank(_ name: String) -> Int {
            name.first.flatMap { levels.firstIndex(of: $0) } ?? levels.count
        }
        return prizes.keys.sorted { (rank($0), $0) < (rank($1), $1) }
    }
    var correctedIssue: String?
    var correctionDate: String?
    let source: String
    let checkedAt: String
    let redNumbers: String
    let blueNumbers: String
    let prizes: [String: Prize]
    let differences: [String]
    let refreshFailed: Bool
}

struct OfficialTicket: Codable, Sendable {
    let isWinning: Bool
    let prizeAmount: Double?
    let different: Bool
    let prizeNames: [String]

    var summary: String {
        guard isWinning else { return "未中奖" }
        let amount = prizeAmount.map(LotteryFormatters.currency) ?? "奖金待确认"
        return "\(prizeNames.joined(separator: "、")) · \(amount)"
    }
}

enum VerificationStatus: String, CaseIterable, Codable, Sendable {
    case pending, matched, mismatch, partial, unavailable

    var title: String {
        switch self {
        case .pending: "待核对"
        case .matched: "开奖一致"
        case .mismatch: "开奖有差异"
        case .partial: "奖级待补全"
        case .unavailable: "官方数据暂不可用"
        }
    }
}

struct VerificationLabel: View {
    let status: VerificationStatus?
    var ticket: OfficialTicket?
    var settlement: SettlementInfo?
    var compact = false
    var supplemented = false

    private var warning: Bool { ticket?.different == true || status == .mismatch }

    private var shortTitle: String {
        if settlement?.changed == true { return "公告更新" }
        if settlement != nil { return "官方结算" }
        if warning { return "有差异" }
        if supplemented { return "已补全" }
        switch status ?? .pending {
        case .pending: return "待核对"
        case .matched: return "已核对"
        case .partial: return "待补全"
        case .unavailable: return "待重试"
        case .mismatch: return "有差异"
        }
    }

    var body: some View {
        let title = ticket?.different == true ? "中奖结果有差异" : supplemented ? "官方已补全" : (status ?? .pending).title
        let fullTitle = settlement == nil ? title : title + (settlement?.changed == true ? " · 公告已更新" : " · 已按官方结算")
        let adopted = compact && settlement?.changed == false
        let icon = adopted ? "checkmark.seal.fill" : warning ? "exclamationmark.triangle.fill" : status == .matched ? "checkmark.seal.fill" : "clock"
        let tint: Color = adopted ? LotteryPalette.jade : warning ? .red : settlement?.changed == true ? .orange : status == .matched ? LotteryPalette.jade : .secondary

        HStack(spacing: 3) {
            Image(systemName: icon)
            Text(compact ? shortTitle : fullTitle)
                .lineLimit(compact ? 1 : nil)
        }
        .font(compact ? .caption2.weight(.semibold) : .caption.weight(.semibold))
        .foregroundStyle(tint)
        .padding(.horizontal, compact ? 6 : 0)
        .padding(.vertical, compact ? 4 : 0)
        .background(tint.opacity(compact ? 0.09 : 0), in: .capsule)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("官方核对，\(fullTitle)")
    }
}

struct OfficialVerificationView: View {
    let status: VerificationStatus?
    let official: OfficialDraw?
    var verificationMessage: String?
    var ticket: OfficialTicket?
    var settlement: SettlementInfo?

    let drawId: String?
    var ticketId: String?
    let lotteryCode: String
    let issue: String
    let onVerified: (DrawResult) -> Void
    let onSettled: (SettlementResult) -> Void

    var body: some View {
        Section {
            VerificationLabel(status: status, ticket: ticket, settlement: settlement, supplemented: official?.isSupplemented == true)
            if let verificationMessage {
                Text(verificationMessage).font(.callout).foregroundStyle(.orange)
            }
            if let official {
                if official.isSupplemented, let levels = official.supplementedPrizes {
                    Text("已用官方公告补全" + levels.joined(separator: "、") + "。")
                        .font(.footnote).foregroundStyle(LotteryPalette.jade)
                }
                if official.refreshFailed {
                    Text("本次查询失败，仍显示上次核对结果。").foregroundStyle(.orange)
                }
                if let ticket {
                    LabeledContent("按官方数据复算", value: ticket.summary)
                }
                NumberBalls(redNumbers: official.redNumbers, blueNumbers: official.blueNumbers)
                ForEach(official.differences, id: \.self) { message in
                    Text(message).font(.callout).foregroundStyle(.orange)
                }
                if !official.prizes.isEmpty {
                    DisclosureGroup("官方单注奖金与注数") {
                        ForEach(official.orderedPrizeNames, id: \.self) { name in
                            if let prize = official.prizes[name] {
                                LabeledContent(name, value: "\(LotteryFormatters.currency(prize.singleBonus)) · \(prize.winnerCount) 注")
                            }
                        }
                    }
                }
                LabeledContent(official.source, value: LotteryFormatters.displayDateTime(official.checkedAt))
                    .font(.caption)
                    .foregroundStyle(.secondary)
            }
            if let drawId {
                SettlementControl(
                    drawId: drawId, ticketId: ticketId, lotteryCode: lotteryCode, issue: issue,
                    official: official, settlement: settlement, onVerified: onVerified, onSettled: onSettled
                )
            }
        } header: {
            Text("官方核对")
        } footer: {
            Text("活动派奖未计入官方结算，兑奖请以官方公告为准。")
        }
    }
}

private struct SettlementControl: View {
    @Environment(AppSession.self) private var session
    let drawId: String
    let ticketId: String?
    let lotteryCode: String
    let issue: String
    let official: OfficialDraw?
    let settlement: SettlementInfo?
    let onVerified: (DrawResult) -> Void
    let onSettled: (SettlementResult) -> Void

    @State private var showConfirmation = false
    @State private var restoring = false
    @State private var verifying = false
    @State private var proposed: OfficialDraw?
    @State private var saving = false
    @State private var errorMessage: String?
    @State private var completed: String?

    private var supported: Bool {
        let canonical = issue.count == 5 ? "20" + issue : issue
        return lotteryCode == "ssq" || (lotteryCode == "dlt" && canonical >= "2019019")
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            Button(verifying ? "核对中…" : "官方核对并补全", systemImage: "checkmark.seal") {
                Task { await verify() }
            }
            .buttonStyle(.bordered)
            if let settlement {
                Text("当前按官方结算 · \(LotteryFormatters.displayDateTime(settlement.checkedAt))")
                    .font(.footnote.weight(.medium))
                if settlement.changed {
                    Text("最新公告与已采用的结果不同，当前仍按以下号码结算。")
                        .foregroundStyle(.orange)
                    NumberBalls(redNumbers: settlement.redNumbers, blueNumbers: settlement.blueNumbers, compact: true)
                }
            }
            if let official, !official.refreshFailed, supported, !official.prizes.isEmpty,
               official.correctedIssue != nil || settlement == nil || settlement?.changed == true {
                Button(settlement == nil ? "以官方为准" : "采用最新公告") {
                    proposed = official
                    restoring = false
                    showConfirmation = true
                }
                .buttonStyle(.borderedProminent)
            }
            if settlement != nil {
                Button("恢复接口结算") {
                    proposed = nil
                    restoring = true
                    showConfirmation = true
                }
                .buttonStyle(.bordered)
            }
            if saving { ProgressView("正在重算本期奖金") }
            if let errorMessage { ErrorBanner(message: errorMessage) }
            if let completed { Text(completed).font(.footnote).foregroundStyle(.secondary) }
        }
        .disabled(saving || verifying)
        .confirmationDialog(
            "\(LotteryKind(rawValue: lotteryCode)?.name ?? lotteryCode)第 \(issue) 期",
            isPresented: $showConfirmation,
            titleVisibility: .visible
        ) {
            Button(restoring ? "恢复接口并重算" : "按官方结果重算") {
                Task { await save() }
            }
            Button("取消", role: .cancel) {}
        } message: {
            if let corrected = proposed?.correctedIssue {
                Text("\(proposed?.correctionDate ?? "") 官方为第 \(corrected) 期。是否更正对应票据和推荐的期号，并按官方结果重算奖金和统计？")
            } else {
                Text((proposed?.differences.prefix(3).joined(separator: "\n") ?? "") + "\n将重算此账号本期全部票据和推荐，并更新中奖统计。")
            }
        }
    }

    private func verify() async {
        guard !verifying, !saving, let api = session.api else { return }
        verifying = true
        completed = nil
        errorMessage = nil
        defer { verifying = false }
        do {
            let updated = try await api.verifyDraw(id: drawId, ticketId: ticketId)
            onVerified(updated)
            session.ticketHistoryRevision += 1
            if supported, updated.shouldConfirmOfficial {
                proposed = updated.official
                restoring = false
                showConfirmation = true
            }
        } catch {
            errorMessage = error.localizedDescription
        }
    }

    private func save() async {
        guard !saving, let api = session.api else { return }
        saving = true
        errorMessage = nil
        completed = nil
        defer { saving = false }
        do {
            let payload = SettlementPayload(
                source: restoring ? "jisuapi" : "official",
                checkedAt: restoring ? nil : proposed?.checkedAt,
                ticketId: ticketId,
                correctedIssue: restoring ? nil : proposed?.correctedIssue
            )
            let result = try await api.settleDraw(id: drawId, payload: payload)
            onSettled(result)
            session.ticketHistoryRevision += 1
            completed = "已重算 \(result.ticketCount) 张票据、\(result.recommendationCount) 条推荐，统计已更新。"
        } catch {
            errorMessage = error.localizedDescription
        }
    }
}

extension DrawResult {
    var shouldConfirmOfficial: Bool {
        guard let official, !official.refreshFailed, !official.prizes.isEmpty else { return false }
        return official.correctedIssue != nil || settlement?.changed == true ||
            ((verificationStatus == .mismatch || officialTicket?.different == true) && settlement == nil)
    }
}
