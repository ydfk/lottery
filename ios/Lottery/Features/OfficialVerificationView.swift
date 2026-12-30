import SwiftUI

struct OfficialDraw: Codable, Sendable {
    struct Prize: Codable, Sendable {
        let winnerCount: Int
        let singleBonus: Double
    }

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

    private var warning: Bool { ticket?.different == true || status == .mismatch }

    private var shortTitle: String {
        if settlement?.changed == true { return "公告更新" }
        if warning { return "有差异" }
        if settlement != nil { return "官方结算" }
        switch status ?? .pending {
        case .pending: return "待核对"
        case .matched: return "已核对"
        case .partial: return "待补全"
        case .unavailable: return "待重试"
        case .mismatch: return "有差异"
        }
    }

    var body: some View {
        let title = ticket?.different == true ? "中奖结果有差异" : (status ?? .pending).title
        let fullTitle = settlement == nil ? title : title + (settlement?.changed == true ? " · 公告已更新" : " · 已按官方结算")
        let icon = warning ? "exclamationmark.triangle.fill" : status == .matched ? "checkmark.seal.fill" : "clock"
        let tint: Color = warning ? .red : settlement?.changed == true ? .orange : status == .matched ? LotteryPalette.jade : .secondary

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
    let onSettled: (SettlementResult) -> Void

    var body: some View {
        Section {
            VerificationLabel(status: status, ticket: ticket, settlement: settlement)
            if let verificationMessage {
                Text(verificationMessage).font(.callout).foregroundStyle(.orange)
            }
            if let official {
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
                        ForEach(official.prizes.keys.sorted(), id: \.self) { name in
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
                    official: official, settlement: settlement, onSettled: onSettled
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
    let onSettled: (SettlementResult) -> Void

    @State private var showConfirmation = false
    @State private var restoring = false
    @State private var saving = false
    @State private var errorMessage: String?
    @State private var completed: String?

    private var supported: Bool {
        let canonical = issue.count == 5 ? "20" + issue : issue
        return lotteryCode == "ssq" || (lotteryCode == "dlt" && canonical >= "2019019")
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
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
               settlement == nil || settlement?.changed == true {
                Button(settlement == nil ? "以官方为准" : "采用最新公告") {
                    restoring = false
                    showConfirmation = true
                }
                .buttonStyle(.borderedProminent)
            }
            if settlement != nil {
                Button("恢复接口结算") {
                    restoring = true
                    showConfirmation = true
                }
                .buttonStyle(.bordered)
            }
            if saving { ProgressView("正在重算本期奖金") }
            if let errorMessage { ErrorBanner(message: errorMessage) }
            if let completed { Text(completed).font(.footnote).foregroundStyle(.secondary) }
        }
        .disabled(saving)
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
            Text("将重算此账号本期全部票据和推荐，并更新中奖统计。可随时切换结算来源。")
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
                checkedAt: restoring ? nil : official?.checkedAt,
                ticketId: ticketId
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
