import Observation
import SwiftUI

@MainActor
@Observable
private final class HistoryModel {
    var items: [Ticket] = []
    var lottery = ""
    var status = ""
    var sort = "latest"
    var mismatchOnly = false
    private var requestRevision = 0
    var page = 1
    var total = 0
    var hasMore = false
    var isLoading = false
    var isMutating = false
    var errorMessage: String?

    func load(using api: APIClient?, reset: Bool) async {
        guard let api, reset || !isLoading else { return }
        requestRevision += 1
        let revision = requestRevision
        isLoading = true
        defer { if revision == requestRevision { isLoading = false } }
        do {
            let targetPage = reset ? 1 : page + 1
            let result = try await api.tickets(
                page: targetPage, lottery: lottery, status: status, sort: sort, mismatchOnly: mismatchOnly
            )
            guard revision == requestRevision else { return }
            items = reset ? result.items : items + result.items
            page = result.page
            total = result.total
            hasMore = result.hasMore
            errorMessage = nil
        } catch {
            guard revision == requestRevision else { return }
            errorMessage = error.localizedDescription
        }
    }

    func recheck(_ ticket: Ticket, using api: APIClient?) async -> Ticket? {
        guard let api, !isMutating else { return nil }
        isMutating = true
        defer { isMutating = false }
        do {
            let updated = try await api.recheckTicket(id: ticket.id)
            errorMessage = nil
            if mismatchOnly {
                await load(using: api, reset: true)
            } else {
                replace(updated)
            }
            return updated
        } catch {
            errorMessage = error.localizedDescription
            return nil
        }
    }

    func delete(_ ticket: Ticket, using api: APIClient?) async -> Bool {
        guard let api, !isMutating else { return false }
        isMutating = true
        defer { isMutating = false }
        do {
            _ = try await api.deleteTicket(id: ticket.id)
            items.removeAll { $0.id == ticket.id }
            total = max(0, total - 1)
            return true
        } catch {
            errorMessage = error.localizedDescription
            return false
        }
    }

    private func replace(_ ticket: Ticket) {
        guard let index = items.firstIndex(where: { $0.id == ticket.id }) else { return }
        items[index] = ticket
    }
}

struct HistoryView: View {
    @Environment(AppSession.self) private var session
    @State private var model = HistoryModel()
    @State private var selected: Ticket?
    @State private var deleteCandidate: Ticket?
    @State private var showsFilters = false

    var body: some View {
        List {
            if let errorMessage = model.errorMessage {
                ErrorBanner(message: errorMessage).listRowBackground(Color.clear)
            }
            Section {
                if model.items.isEmpty, !model.isLoading, model.errorMessage == nil {
                    if model.mismatchOnly {
                        EmptyState(icon: "checkmark.circle", title: "未发现不一致", message: "当前范围内没有已核对出差异的票据。")
                            .listRowBackground(Color.clear)
                    } else {
                        EmptyState(icon: "ticket", title: "暂无票据", message: "点按右上角新增第一张彩票。")
                            .listRowBackground(Color.clear)
                    }
                }
                ForEach(Array(model.items.enumerated()), id: \.element.id) { index, ticket in
                    Button { selected = ticket } label: {
                        VStack(spacing: 12) {
                            TicketRow(ticket: ticket)
                            if index < model.items.count - 1 {
                                Divider()
                            }
                        }
                        .contentShape(.rect)
                    }
                        .buttonStyle(.plain)
                        .listRowInsets(EdgeInsets(top: 10, leading: 16, bottom: 0, trailing: 16))
                        .listRowSeparator(.hidden)
                        .swipeActions(edge: .trailing) {
                            Button("删除", systemImage: "trash", role: .destructive) { deleteCandidate = ticket }
                            Button("编辑", systemImage: "pencil") { session.edit(ticket) }.tint(.blue)
                        }
                        .swipeActions(edge: .leading) {
                            Button("重判", systemImage: "arrow.clockwise") {
                                Task { _ = await model.recheck(ticket, using: session.api) }
                            }
                            .tint(LotteryPalette.amber)
                        }
                        .onAppear {
                            if ticket.id == model.items.last?.id, model.hasMore {
                                Task { await model.load(using: session.api, reset: false) }
                            }
                        }
                }
                if model.isLoading { HStack { Spacer(); ProgressView(); Spacer() } }
            } header: {
                HStack {
                    Text("\(model.total) 条记录")
                    Spacer()
                    Button {
                        model.mismatchOnly.toggle()
                        model.items = []
                        model.total = 0
                        model.hasMore = false
                        reload()
                    } label: {
                        Label("只看不一致", systemImage: model.mismatchOnly ? "checkmark.circle.fill" : "exclamationmark.circle")
                            .font(.subheadline.weight(.semibold))
                    }
                    .buttonStyle(.bordered)
                    .tint(model.mismatchOnly ? LotteryPalette.red : LotteryPalette.blue)
                    .accessibilityValue(model.mismatchOnly ? "已开启" : "已关闭")
                }
                .textCase(nil)
            }
        }
        .navigationTitle("历史")
        .toolbar {
            ToolbarItem(placement: .topBarTrailing) {
                Button("筛选", systemImage: "line.3.horizontal.decrease") { showsFilters = true }
            }
            ToolbarItem(placement: .topBarTrailing) {
                Button("新增记录", systemImage: "plus") { session.startNewTicket() }
                    .accessibilityIdentifier("new-ticket")
            }
        }
        .refreshable { await model.load(using: session.api, reset: true) }
        .task { await model.load(using: session.api, reset: true) }
        .onChange(of: session.selectedTab) { _, tab in if tab == .history { reload() } }
        .onChange(of: session.ticketHistoryRevision) { _, _ in reload() }
        .sheet(item: $selected) { ticketDetail(selected ?? $0) }
        .sheet(isPresented: $showsFilters) {
            HistoryFilterSheet(lottery: model.lottery, status: model.status, sort: model.sort) { lottery, status, sort in
                model.lottery = lottery
                model.status = status
                model.sort = sort
                reload()
            }
        }
        .confirmationDialog(
            "删除这条票据记录？",
            isPresented: Binding(get: { deleteCandidate != nil }, set: { if !$0 { deleteCandidate = nil } }),
            titleVisibility: .visible
        ) {
            Button("删除票据和关联图片", role: .destructive) {
                guard let ticket = deleteCandidate else { return }
                Task {
                    if await model.delete(ticket, using: session.api) { selected = nil }
                    deleteCandidate = nil
                }
            }
        } message: {
            Text("号码、上传记录和未被其他记录使用的原图会一并删除。")
        }
    }

    private func ticketDetail(_ ticket: Ticket) -> some View {
        NavigationStack {
            List {
                Section {
                    HStack {
                        Text(LotteryKind(rawValue: ticket.lotteryCode)?.name ?? ticket.lotteryCode)
                        Text("第 \(ticket.issue) 期").foregroundStyle(.secondary)
                        Spacer()
                        StatusPill(status: ticket.status)
                    }
                    if !ticket.drawRedNumbers.isEmpty {
                        NumberBalls(redNumbers: ticket.drawRedNumbers, blueNumbers: ticket.drawBlueNumbers)
                    }
                    LotteryDateStrip(
                        createdAt: ticket.createdAt,
                        drawDate: ticket.drawDate ?? ticket.manualDrawDate
                    )
                    Text("购买 \(LotteryFormatters.displayDateTime(ticket.purchasedAt))")
                        .font(.caption2)
                        .foregroundStyle(.secondary)
                }
                if !ticket.drawRedNumbers.isEmpty {
                    OfficialVerificationView(
                        status: ticket.verificationStatus, official: ticket.official,
                        verificationMessage: ticket.verificationMessage, ticket: ticket.officialTicket,
                        settlement: ticket.settlement, drawId: ticket.drawId, ticketId: ticket.id,
                        lotteryCode: ticket.lotteryCode, issue: ticket.issue,
                        onVerified: { draw in
                            guard selected?.id == ticket.id else { return }
                            if let verified = draw.verifiedTicket, verified.id == ticket.id {
                                selected = verified
                                return
                            }
                            var updated = ticket
                            updated.verificationStatus = draw.verificationStatus
                            updated.verificationMessage = draw.verificationMessage
                            updated.official = draw.official
                            updated.officialTicket = draw.officialTicket
                            updated.settlement = draw.settlement
                            selected = updated
                        }
                    ) { result in
                        if selected?.id == ticket.id, let updated = result.ticket { selected = updated }
                    }
                    .disabled(model.isMutating)
                }
                Section("购买号码") {
                    ForEach(ticket.entries) { entry in
                        VStack(alignment: .leading, spacing: 8) {
                            HitNumberBalls(
                                redNumbers: entry.redNumbers,
                                blueNumbers: entry.blueNumbers,
                                drawRedNumbers: ticket.drawRedNumbers,
                                drawBlueNumbers: ticket.drawBlueNumbers,
                                compact: true
                            )
                            HStack {
                                Text("\(entry.multiple) 倍\(entry.isAdditional ? " · 追加" : "")")
                                Spacer()
                                if !entry.prizeName.isEmpty {
                                    Text("\(entry.prizeName) · \(LotteryFormatters.currency(entry.prizeAmount))")
                                        .foregroundStyle(LotteryPalette.jade)
                                }
                            }
                            .font(.caption)
                            .foregroundStyle(.secondary)
                            if !entry.matchSummary.isEmpty {
                                Text(entry.matchSummary).font(.caption2).foregroundStyle(.secondary)
                            }
                        }
                        .padding(.vertical, 2)
                    }
                }
                Section("金额") {
                    LabeledContent("花费", value: LotteryFormatters.currency(ticket.costAmount))
                    LabeledContent("中奖", value: LotteryFormatters.currency(ticket.prizeAmount))
                }
                if let recommendation = ticket.recommendation {
                    recommendationSection(
                        recommendation,
                        drawRedNumbers: ticket.drawRedNumbers,
                        drawBlueNumbers: ticket.drawBlueNumbers
                    )
                } else if ticket.recommendationId != nil {
                    Section("关联推荐") {
                        Label("关联推荐暂不可用", systemImage: "link.badge.plus")
                            .foregroundStyle(.secondary)
                    }
                }
                if !ticket.imageUrl.isEmpty {
                    Section("票据原图") { RemoteTicketImage(path: ticket.imageUrl) }
                }
                if !ticket.notes.isEmpty { Section("备注") { Text(ticket.notes) } }
            }
            .navigationTitle("票据详情")
            .toolbar {
                ToolbarItemGroup(placement: .bottomBar) {
                    Button("编辑", systemImage: "pencil") { selected = nil; session.edit(ticket) }
                    Button("重判", systemImage: "arrow.clockwise") {
                        Task { if let updated = await model.recheck(ticket, using: session.api) { selected = updated } }
                    }
                    Button("删除", systemImage: "trash", role: .destructive) { deleteCandidate = ticket }
                }
            }
        }
        .presentationDetents([.medium, .large])
    }

    private func recommendationSection(
        _ recommendation: TicketRecommendation,
        drawRedNumbers: String,
        drawBlueNumbers: String
    ) -> some View {
        Section("关联推荐") {
            HStack {
                Label("已关联推荐", systemImage: "link.circle.fill")
                    .font(.subheadline.weight(.semibold))
                    .foregroundStyle(LotteryPalette.blue)
                Spacer()
                Text("第 \(recommendation.issue) 期").foregroundStyle(.secondary)
            }
            LotteryDateStrip(createdAt: recommendation.createdAt, drawDate: recommendation.drawDate)
            if !recommendation.summary.isEmpty {
                Text(recommendation.summary).font(.subheadline)
            }
            ForEach(recommendation.entries) { entry in
                VStack(alignment: .leading, spacing: 7) {
                    HStack {
                        Text("推荐 \(entry.sequence)").font(.caption.weight(.semibold))
                        Spacer()
                        if !entry.prizeName.isEmpty {
                            Text(entry.prizeName).foregroundStyle(LotteryPalette.jade)
                        }
                    }
                    HitNumberBalls(
                        redNumbers: entry.redNumbers,
                        blueNumbers: entry.blueNumbers,
                        drawRedNumbers: drawRedNumbers,
                        drawBlueNumbers: drawBlueNumbers,
                        compact: true
                    )
                }
                .padding(.vertical, 2)
            }
        }
    }

    private func reload() {
        Task { await model.load(using: session.api, reset: true) }
    }
}

private struct HistoryFilterSheet: View {
    @Environment(\.dismiss) private var dismiss
    @State private var lottery: String
    @State private var status: String
    @State private var sort: String
    let onApply: (String, String, String) -> Void

    init(
        lottery: String,
        status: String,
        sort: String,
        onApply: @escaping (String, String, String) -> Void
    ) {
        _lottery = State(initialValue: lottery)
        _status = State(initialValue: status)
        _sort = State(initialValue: sort)
        self.onApply = onApply
    }

    var body: some View {
        NavigationStack {
            Form {
                Picker("彩票类型", selection: $lottery) {
                    Text("全部彩种").tag("")
                    ForEach(LotteryKind.allCases) { kind in Text(kind.name).tag(kind.rawValue) }
                }
                Picker("状态", selection: $status) {
                    Text("全部状态").tag("")
                    Text("待开奖").tag("pending")
                    Text("已中奖").tag("won")
                    Text("未中奖").tag("not_won")
                }
                Picker("排序", selection: $sort) {
                    Text("最新购买").tag("latest")
                    Text("最早购买").tag("oldest")
                    Text("奖金最高").tag("prize_high")
                    Text("花费最高").tag("cost_high")
                }
            }
            .navigationTitle("筛选历史记录")
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("取消") { dismiss() } }
                ToolbarItem(placement: .confirmationAction) {
                    Button("应用") {
                        onApply(lottery, status, sort)
                        dismiss()
                    }
                }
            }
        }
        .presentationDetents([.medium])
    }
}

struct TicketRow: View {
    let ticket: Ticket

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            header
            LotteryDateStrip(
                createdAt: ticket.createdAt,
                drawDate: ticket.drawDate ?? ticket.manualDrawDate
            )
            LotteryEntryNumbersList(
                entries: LotteryEntryDisplay.tickets(ticket.entries),
                drawRedNumbers: ticket.drawRedNumbers,
                drawBlueNumbers: ticket.drawBlueNumbers
            )
            HStack {
                Text("花费 \(LotteryFormatters.currency(ticket.costAmount))")
                Spacer()
                Text("中奖 \(LotteryFormatters.currency(ticket.prizeAmount))")
                    .foregroundStyle(ticket.prizeAmount > 0 ? LotteryPalette.jade : .secondary)
            }
            .font(.caption)
            .foregroundStyle(.secondary)
        }
        .padding(.vertical, 2)
        .fixedSize(horizontal: false, vertical: true)
    }

    private var header: some View {
        ViewThatFits(in: .horizontal) {
            HStack(spacing: 4) {
                identity
                Spacer(minLength: 0)
                statuses
            }
            HStack(spacing: 4) {
                Text(LotteryKind(rawValue: ticket.lotteryCode)?.name ?? ticket.lotteryCode).font(.subheadline.bold())
                Text(ticket.issue).font(.subheadline).foregroundStyle(.secondary)
                recommendationTag
                Spacer(minLength: 0)
                statuses
            }
            VStack(alignment: .leading, spacing: 6) {
                identity
                statuses
            }
        }
    }

    private var statuses: some View {
        HStack(spacing: 5) {
            if !ticket.drawRedNumbers.isEmpty {
                VerificationLabel(
                    status: ticket.verificationStatus, ticket: ticket.officialTicket,
                    settlement: ticket.settlement, compact: true, official: ticket.official
                )
            }
            StatusPill(status: ticket.status)
        }
    }

    private var identity: some View {
        HStack(spacing: 7) {
            Text(LotteryKind(rawValue: ticket.lotteryCode)?.name ?? ticket.lotteryCode)
                .font(.headline)
            Text("第 \(ticket.issue) 期")
                .foregroundStyle(.secondary)
            recommendationTag
        }
    }

    @ViewBuilder private var recommendationTag: some View {
        if ticket.recommendation != nil || ticket.recommendationId != nil {
            Text("推荐")
                .font(.caption2.weight(.semibold))
                .foregroundStyle(LotteryPalette.blue)
        }
    }
}

private struct RemoteTicketImage: View {
    @Environment(AppSession.self) private var session
    let path: String
    @State private var url: URL?

    var body: some View {
        AsyncImage(url: url) { phase in
            switch phase {
            case let .success(image): image.resizable().scaledToFit().clipShape(.rect(cornerRadius: 16))
            case .failure: ContentUnavailableView("图片加载失败", systemImage: "photo.badge.exclamationmark")
            default: HStack { Spacer(); ProgressView(); Spacer() }.frame(height: 160)
            }
        }
        .task { url = await session.api?.absoluteImageURL(path) }
    }
}
