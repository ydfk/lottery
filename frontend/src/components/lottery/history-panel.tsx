import {
  useDeferredValue,
  useEffect,
  useMemo,
  useRef,
  useState,
  useTransition,
  type MouseEvent,
} from "react";
import { format } from "date-fns";
import { ArrowDownWideNarrow, Check, ChevronDown, CircleAlert, Pencil, SlidersHorizontal } from "lucide-react";
import { useBatchSelection, type BatchSelection } from "./batch-selection";
import { BatchVerification } from "@/components/lottery/batch-verification";
import { VerificationBadge } from "@/components/lottery/official-verification";
import { Badge } from "@/components/ui/badge";
import { Card, CardContent } from "@/components/ui/card";
import { Button } from "@/components/ui/button";
import { TicketImportDialog } from "@/components/lottery/ticket-import-dialog";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import type { LotteryDisplayMode } from "@/components/lottery/display-mode-toggle";
import { DetailSheet } from "@/components/lottery/detail-sheet";
import { NumberBalls } from "@/components/lottery/number-balls";
import { TicketCard } from "@/components/lottery/ticket-card";
import {
  formatLotteryIssue,
  getLotteryDisplayName,
  lotteryDisplayOptions,
} from "@/lib/lottery-display";
import type { SettleDraw, Ticket, TicketHistoryFilters, TicketImportResult } from "@/types/lottery";

const statusLabelMap: Record<string, string> = {
  pending: "待开奖",
  won: "已中奖",
  not_won: "未中奖",
};

const statusClassMap: Record<string, string> = {
  pending: "border-amber-200 bg-amber-50 text-amber-700",
  won: "border-emerald-200 bg-emerald-50 text-emerald-700",
  not_won: "border-rose-200 bg-rose-50 text-rose-700",
};

interface TicketVerificationProps {
  verifyingId: string;
  onVerify: (id: string, ticketId: string) => void;
}

function TicketVerificationButton({ ticket, verifyingId, onVerify }: TicketVerificationProps & { ticket: Ticket }) {
  const id = ticket.drawId;
  if (!id) return null;
  return (
    <Button type="button" size="sm" variant="outline" disabled={!!verifyingId} onClick={() => onVerify(id, ticket.id)}>
      {verifyingId === id ? "核对中…" : ticket.official ? "再次核对" : "核对"}
    </Button>
  );
}

interface HistoryPanelProps extends TicketVerificationProps {
  onBatchRefresh?: () => Promise<void>;
  onSettle: SettleDraw;
  displayMode: LotteryDisplayMode;
  tickets: Ticket[];
  filters: TicketHistoryFilters;
  loading: boolean;
  loadingMore: boolean;
  hasMore: boolean;
  page: number;
  pageSize: number;
  total: number;
  selectedTicket: Ticket | null;
  recheckPending: boolean;
  deletePending: boolean;
  onFiltersChange: (filters: TicketHistoryFilters) => void;
  onLoadMore: () => void;
  onPageChange: (page: number) => void;
  onImportTickets: (workbook: File, imagesZip: File | null) => Promise<TicketImportResult>;
  onOpenRecord: () => void;
  onSelectTicket: (ticket: Ticket | null) => void;
  onEditTicket: (ticket: Ticket) => void;
  onRecheckTicket: (ticketId: string) => void;
  onDeleteTicket: (ticket: Ticket) => void;
}

const statusFilterOptions = [
  { value: "", label: "全部" },
  { value: "won", label: "已中奖" },
  { value: "not_won", label: "未中奖" },
  { value: "pending", label: "待开奖" },
];

const sortOptions = [
  { value: "latest", label: "最新录入" },
  { value: "oldest", label: "最早录入" },
  { value: "prize_high", label: "中奖金额" },
  { value: "cost_high", label: "花费金额" },
];

function HistoryTable(props: TicketVerificationProps & {
  selection?: BatchSelection;
  items: Ticket[];
  recheckPending: boolean;
  onSelectTicket: (ticket: Ticket) => void;
  onEditTicket: (ticket: Ticket) => void;
  onRecheckTicket: (ticketId: string) => void;
}) {
  const { items, recheckPending, onSelectTicket, onEditTicket, onRecheckTicket } = props;

  return (
    <Card className="border-white/60 bg-white/85 shadow-[0_16px_40px_rgba(15,23,42,0.08)] backdrop-blur">
      <CardContent className="p-0">
        <Table className="min-w-[1120px]">
          <TableHeader>
            <TableRow className="bg-slate-50/80">
              {props.selection && <TableHead className="w-10 pl-4">{props.selection.checkbox("全选当前页期次", !!props.verifyingId)}</TableHead>}
              <TableHead className="pl-4">彩种</TableHead>
              <TableHead>来源</TableHead>
              <TableHead>期号</TableHead>
              <TableHead>状态</TableHead>
              <TableHead>开奖号码</TableHead>
              <TableHead>花费</TableHead>
              <TableHead>中奖</TableHead>
              <TableHead>录入时间</TableHead>
              <TableHead className="w-[180px] pr-4 text-right">操作</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {items.map((ticket) => (
              <TableRow key={ticket.id}>
                {props.selection && (
                  <TableCell className="w-10 pl-4">
                    {props.selection.checkbox(`选择${getLotteryDisplayName(ticket.lotteryCode)}第${ticket.issue}期`, !!props.verifyingId, ticket.drawId ?? "")}
                  </TableCell>
                )}
                <TableCell className="pl-4">
                  <Badge variant="secondary">{getLotteryDisplayName(ticket.lotteryCode)}</Badge>
                </TableCell>
                <TableCell className="text-slate-600">
                  {ticket.recommendationId ? "推荐购买" : "手动录入"}
                </TableCell>
                <TableCell className="font-medium text-slate-900">
                  第 {formatLotteryIssue(ticket.lotteryCode, ticket.issue)} 期
                  {ticket.drawDate ? (
                    <p className="mt-1 text-xs font-normal text-slate-500">
                      {format(new Date(ticket.drawDate), "yyyy-MM-dd")}
                    </p>
                  ) : null}
                </TableCell>
                <TableCell>
                  <span
                    className={`inline-flex items-center rounded-full border px-3 py-1 text-xs font-semibold ${
                      statusClassMap[ticket.status] ||
                      "border-slate-200 bg-slate-100 text-slate-700"
                    }`}
                  >
                    {statusLabelMap[ticket.status] || ticket.status}
                  </span>
                  {ticket.drawRedNumbers && (
                    <div className="mt-1 flex items-center gap-2">
                      <VerificationBadge result={ticket} />
                      <TicketVerificationButton ticket={ticket} verifyingId={props.verifyingId} onVerify={props.onVerify} />
                    </div>
                  )}
                </TableCell>
                <TableCell className="min-w-[220px]">
                  {ticket.drawRedNumbers && ticket.drawBlueNumbers ? (
                    <NumberBalls
                      redNumbers={ticket.drawRedNumbers}
                      blueNumbers={ticket.drawBlueNumbers}
                      compact
                    />
                  ) : (
                    <span className="text-sm text-slate-400">待开奖</span>
                  )}
                </TableCell>
                <TableCell className="font-medium text-slate-900">
                  ¥ {ticket.costAmount.toFixed(2)}
                </TableCell>
                <TableCell
                  className={
                    ticket.prizeAmount > 0 ? "font-medium text-emerald-600" : "text-slate-900"
                  }
                >
                  ¥ {ticket.prizeAmount.toFixed(2)}
                </TableCell>
                <TableCell className="text-slate-500">
                  {format(new Date(ticket.purchasedAt), "yyyy-MM-dd HH:mm")}
                </TableCell>
                <TableCell className="pr-4">
                  <div className="flex justify-end gap-2">
                    <Button
                      type="button"
                      variant="ghost"
                      size="sm"
                      className="h-8 rounded-full"
                      onClick={() => onSelectTicket(ticket)}
                    >
                      详情
                    </Button>
                    <Button
                      type="button"
                      variant="ghost"
                      size="sm"
                      className="h-8 rounded-full"
                      onClick={() => onEditTicket(ticket)}
                    >
                      <Pencil className="mr-1 size-3.5" />
                      编辑
                    </Button>
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      className="h-8 rounded-full"
                      disabled={recheckPending}
                      onClick={() => onRecheckTicket(ticket.id)}
                    >
                      {recheckPending ? "判奖中" : "重判"}
                    </Button>
                  </div>
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      </CardContent>
    </Card>
  );
}

export function HistoryPanel(props: HistoryPanelProps) {
  const {
    displayMode,
    tickets,
    filters,
    loading,
    loadingMore,
    hasMore,
    page,
    pageSize,
    total,
    selectedTicket,
    recheckPending,
    deletePending,
    onFiltersChange,
    onLoadMore,
    onPageChange,
    onImportTickets,
    onOpenRecord,
    onSelectTicket,
    onEditTicket,
    onRecheckTicket,
    onDeleteTicket,
  } = props;
  const loadMoreTriggerRef = useRef<HTMLDivElement | null>(null);
  const selection = useBatchSelection(tickets.map((ticket) => ticket.drawId ?? ""), JSON.stringify([displayMode, filters]));
  const [batchRunning, setBatchRunning] = useState(false);
  const [filtersOpen, setFiltersOpen] = useState(false);
  const [, startTransition] = useTransition();
  const isWebDisplay = displayMode === "web";
  const deferredFilters = useDeferredValue(filters);
  const hasActiveFilters = Boolean(
    deferredFilters.lotteryCode || deferredFilters.status || deferredFilters.sort !== "latest"
  );
  const pageCount = Math.max(1, Math.ceil(total / pageSize));
  const activeFilterLabels = useMemo(() => {
    const labels: string[] = [];
    if (deferredFilters.lotteryCode) {
      labels.push(getLotteryDisplayName(deferredFilters.lotteryCode));
    }
    if (deferredFilters.status) {
      labels.push(statusLabelMap[deferredFilters.status] || deferredFilters.status);
    }
    if (deferredFilters.sort && deferredFilters.sort !== "latest") {
      const sortLabel = sortOptions.find((item) => item.value === deferredFilters.sort)?.label;
      if (sortLabel) {
        labels.push(sortLabel);
      }
    }
    return labels;
  }, [deferredFilters]);

  useEffect(() => {
    const target = loadMoreTriggerRef.current;
    if (isWebDisplay || !target || !hasMore || loading || loadingMore) {
      return;
    }

    const observer = new IntersectionObserver(
      (entries) => {
        if (entries.some((entry) => entry.isIntersecting)) {
          onLoadMore();
        }
      },
      {
        rootMargin: "160px 0px",
      }
    );

    observer.observe(target);
    return () => observer.disconnect();
  }, [hasMore, isWebDisplay, loading, loadingMore, onLoadMore]);

  useEffect(() => {
    if (hasActiveFilters) {
      setFiltersOpen(true);
    }
  }, [hasActiveFilters]);

  function updateFilters(nextFilters: TicketHistoryFilters) {
    startTransition(() => {
      onFiltersChange(nextFilters);
    });
  }

  function handleClearFilters(event: MouseEvent<HTMLButtonElement>) {
    event.stopPropagation();
    updateFilters({
      lotteryCode: "",
      status: "",
      sort: "latest",
    });
  }

  return (
    <div className="space-y-6">
      <section className="min-w-0 rounded-[1.6rem] border border-white/60 bg-white/88 p-4 shadow-[0_16px_40px_rgba(15,23,42,0.08)] backdrop-blur">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <div className="flex flex-wrap items-center gap-2">
            <Badge className="bg-slate-900 text-white hover:bg-slate-900">历史</Badge>
            <h2 className="text-base font-semibold text-slate-950">记录</h2>
            <span className="text-xs text-slate-500">{total} 条</span>
            <button
              type="button"
              aria-pressed={!!filters.mismatchOnly}
              disabled={batchRunning || !!props.verifyingId || recheckPending}
              onClick={() => updateFilters({ ...filters, mismatchOnly: !filters.mismatchOnly })}
              className="inline-flex min-h-10 shrink-0 items-center gap-1 rounded-full border border-slate-200 bg-white px-3 text-sm font-medium text-slate-700 transition hover:bg-slate-50 aria-pressed:border-rose-700 aria-pressed:bg-rose-700 aria-pressed:text-white disabled:opacity-50"
            >
              {filters.mismatchOnly ? (
                <Check aria-hidden className="size-4" />
              ) : (
                <CircleAlert aria-hidden className="size-4 text-rose-700" />
              )}
              只看不一致
            </button>
          </div>
          {props.onBatchRefresh && (
            <BatchVerification
              key={JSON.stringify(filters)}
              selection={selection}
              scopeLabel={`仅核对已购票期次 · ${[...activeFilterLabels, filters.mismatchOnly && "只看不一致"].filter(Boolean).join(" · ") || "全部购买历史"} · 共 ${total} 张票`}
              filters={{
                lotteryCode: filters.lotteryCode,
                ticketStatus: filters.status,
                mismatchOnly: filters.mismatchOnly,
                purchasedOnly: true,
                issue: "",
                drawDate: "",
                sort: "latest",
              }}
              running={batchRunning}
              onRunningChange={setBatchRunning}
              disabled={loading || loadingMore || !!props.verifyingId || !!recheckPending || !total}
              onRefresh={props.onBatchRefresh}
            />
          )}
          <fieldset disabled={batchRunning} className="flex min-w-0 flex-wrap items-center gap-2">
            {hasActiveFilters && !filtersOpen ? (
              <div className="hidden items-center gap-2 sm:flex">
                {activeFilterLabels.map((label) => (
                  <span
                    key={label}
                    className="rounded-full bg-slate-100 px-3 py-1 text-xs text-slate-600"
                  >
                    {label}
                  </span>
                ))}
              </div>
            ) : null}
            <TicketImportDialog onImport={onImportTickets} />
            {isWebDisplay ? (
              <Button
                type="button"
                variant="secondary"
                size="sm"
                className="h-10 rounded-full px-4"
                onClick={onOpenRecord}
              >
                录入票据
              </Button>
            ) : null}
            <button
              type="button"
              className="flex items-center gap-2 rounded-full border border-slate-200 bg-white px-4 py-2 text-sm text-slate-700 transition hover:border-slate-300 hover:bg-slate-50"
              onClick={() => setFiltersOpen((value) => !value)}
            >
              <SlidersHorizontal className="size-4 text-slate-400" />
              筛选
              <ChevronDown
                className={`size-4 text-slate-400 transition ${filtersOpen ? "rotate-180" : ""}`}
              />
            </button>
          </fieldset>
        </div>

        <fieldset disabled={batchRunning} className="min-w-0">
        {filtersOpen ? (
          <div className="mt-4 space-y-3">
            <div className="grid gap-3 sm:grid-cols-[1fr_1fr]">
              <select
                className="h-11 rounded-2xl border border-slate-200 bg-white px-4 text-sm text-slate-700 outline-none transition focus:border-slate-400"
                value={filters.lotteryCode}
                onChange={(event) => updateFilters({ ...filters, lotteryCode: event.target.value })}
              >
                <option value="">全部彩种</option>
                {lotteryDisplayOptions.map((item) => (
                  <option key={item.code} value={item.code}>
                    {item.name}
                  </option>
                ))}
              </select>

              <label className="flex h-11 items-center gap-3 rounded-2xl border border-slate-200 bg-white px-4 text-sm text-slate-700">
                <ArrowDownWideNarrow className="size-4 text-slate-400" />
                <select
                  className="w-full bg-transparent outline-none"
                  value={filters.sort}
                  onChange={(event) => updateFilters({ ...filters, sort: event.target.value })}
                >
                  {sortOptions.map((item) => (
                    <option key={item.value} value={item.value}>
                      {item.label}
                    </option>
                  ))}
                </select>
              </label>
            </div>

            <div className="flex items-center justify-between gap-3">
              <div className="flex gap-2 overflow-x-auto pb-1">
                {statusFilterOptions.map((item) => {
                  const active = filters.status === item.value;
                  return (
                    <button
                      key={item.value || "all"}
                      type="button"
                      className={`shrink-0 rounded-full px-4 py-2 text-sm font-medium transition ${
                        active
                          ? "bg-slate-900 text-white"
                          : "border border-slate-200 bg-white text-slate-600"
                      }`}
                      onClick={() => updateFilters({ ...filters, status: item.value })}
                    >
                      {item.label}
                    </button>
                  );
                })}
              </div>

              {hasActiveFilters || filters.mismatchOnly ? (
                <button
                  type="button"
                  className="shrink-0 text-sm text-slate-500 transition hover:text-slate-900"
                  onClick={handleClearFilters}
                >
                  清空
                </button>
              ) : null}
            </div>
          </div>
        ) : null}
        </fieldset>
      </section>

      {loading ? (
        <Card className="border-white/60 bg-white/85 backdrop-blur">
          <CardContent className="py-14 text-center text-sm text-slate-500">
            历史记录加载中...
          </CardContent>
        </Card>
      ) : tickets.length > 0 ? (
        <>
          {isWebDisplay ? (
            <HistoryTable
              selection={props.onBatchRefresh ? selection : undefined}
              items={tickets}
              verifyingId={batchRunning ? "batch" : props.verifyingId}
              onVerify={props.onVerify}
              recheckPending={recheckPending}
              onSelectTicket={onSelectTicket}
              onEditTicket={onEditTicket}
              onRecheckTicket={onRecheckTicket}
            />
          ) : (
            <div className="grid gap-4 lg:grid-cols-2">
              {tickets.map((ticket) => (
                <button
                  key={ticket.id}
                  type="button"
                  className="text-left"
                  onClick={() => onSelectTicket(ticket)}
                >
                  <Card className="border-white/60 bg-white/85 shadow-[0_16px_40px_rgba(15,23,42,0.08)] transition hover:-translate-y-0.5 hover:shadow-[0_20px_48px_rgba(15,23,42,0.12)]">
                    <CardContent className="p-5">
                      <div>
                        <div className="flex items-center gap-2">
                          <Badge variant="secondary">
                            {getLotteryDisplayName(ticket.lotteryCode)}
                          </Badge>
                          <Badge variant="secondary">
                            {ticket.recommendationId ? "推荐购买" : "手动录入"}
                          </Badge>
                          <span
                            className={`inline-flex items-center rounded-full border px-3 py-1 text-xs font-semibold ${
                              statusClassMap[ticket.status] ||
                              "border-slate-200 bg-slate-100 text-slate-700"
                            }`}
                          >
                            {statusLabelMap[ticket.status] || ticket.status}
                          </span>
                        </div>
                        {ticket.drawRedNumbers && <div className="mt-2"><VerificationBadge result={ticket} /></div>}
                        <div className="mt-3 flex flex-wrap items-center justify-between gap-3">
                          <p className="text-lg font-semibold text-slate-900">
                            第 {formatLotteryIssue(ticket.lotteryCode, ticket.issue)} 期
                            {ticket.drawDate
                              ? ` · ${format(new Date(ticket.drawDate), "yyyy-MM-dd")}`
                              : ""}
                          </p>
                          {ticket.drawRedNumbers && ticket.drawBlueNumbers ? (
                            <NumberBalls
                              redNumbers={ticket.drawRedNumbers}
                              blueNumbers={ticket.drawBlueNumbers}
                              compact
                            />
                          ) : (
                            <span className="text-sm font-medium text-slate-400">待开奖</span>
                          )}
                        </div>
                        <p className="mt-2 text-sm text-slate-500">
                          {format(new Date(ticket.purchasedAt), "yyyy-MM-dd HH:mm")}
                        </p>
                      </div>

                      <div className="mt-4 flex items-center justify-between gap-4 rounded-2xl bg-slate-50 px-4 py-3">
                        <div className="min-w-0">
                          <p className="text-xs text-slate-500">花费</p>
                          <p className="mt-1 text-base font-semibold text-slate-900">
                            ¥ {ticket.costAmount.toFixed(2)}
                          </p>
                        </div>
                        <div className="h-10 w-px bg-slate-200" />
                        <div className="min-w-0 text-right">
                          <p className="text-xs text-slate-500">中奖</p>
                          <p
                            className={`mt-1 text-base font-semibold ${
                              ticket.prizeAmount > 0 ? "text-emerald-600" : "text-slate-900"
                            }`}
                          >
                            ¥ {ticket.prizeAmount.toFixed(2)}
                          </p>
                        </div>
                      </div>
                    </CardContent>
                  </Card>
                </button>
              ))}
            </div>
          )}

          {isWebDisplay ? (
            <div className="flex flex-wrap items-center justify-between gap-3 rounded-[1.4rem] border border-white/60 bg-white/80 px-4 py-3 shadow-[0_12px_30px_rgba(15,23,42,0.06)] backdrop-blur">
              <p className="text-sm text-slate-500">
                第 {page} / {pageCount} 页，每页 {pageSize} 条
              </p>
              <div className="flex items-center gap-2">
                <Button
                  type="button"
                  variant="secondary"
                  className="h-10 rounded-full px-4"
                  disabled={loading || page <= 1}
                  onClick={() => onPageChange(page - 1)}
                >
                  上一页
                </Button>
                <Button
                  type="button"
                  variant="secondary"
                  className="h-10 rounded-full px-4"
                  disabled={loading || page >= pageCount}
                  onClick={() => onPageChange(page + 1)}
                >
                  下一页
                </Button>
              </div>
            </div>
          ) : hasMore ? (
            <div className="space-y-3">
              <div ref={loadMoreTriggerRef} className="h-4" />
              <div className="flex justify-center">
                <Button
                  type="button"
                  variant="secondary"
                  className="h-11 rounded-2xl px-6"
                  disabled={loadingMore}
                  onClick={onLoadMore}
                >
                  {loadingMore ? "加载中..." : "加载更多"}
                </Button>
              </div>
            </div>
          ) : null}
        </>
      ) : (
        <Card className="border-white/60 bg-white/85 backdrop-blur">
          <CardContent className="py-14 text-center text-sm text-slate-500">
            {filters.mismatchOnly ? "当前范围内没有已核对出差异的票据。" : "当前筛选条件下没有历史记录。"}
          </CardContent>
        </Card>
      )}

      <DetailSheet
        open={Boolean(selectedTicket)}
        title="票据详情"
        rightAction={
          selectedTicket ? (
            <>
              <Button
                type="button"
                variant="ghost"
                className="h-11 rounded-full px-3 text-sm text-slate-700"
                disabled={recheckPending || deletePending}
                onClick={() => onEditTicket(selectedTicket)}
              >
                <Pencil className="mr-1.5 size-4" />
                编辑
              </Button>
              <Button
                type="button"
                variant="ghost"
                className="h-11 rounded-full px-3 text-sm text-slate-700"
                disabled={recheckPending || deletePending}
                onClick={() => onRecheckTicket(selectedTicket.id)}
              >
                {recheckPending ? "判奖中" : "重判"}
              </Button>
              <Button
                type="button"
                variant="ghost"
                className="h-11 rounded-full px-3 text-sm text-rose-600 hover:bg-rose-50 hover:text-rose-700"
                disabled={deletePending || recheckPending}
                onClick={() => onDeleteTicket(selectedTicket)}
              >
                {deletePending ? "删除中" : "删除"}
              </Button>
            </>
          ) : undefined
        }
        onOpenChange={(open) => onSelectTicket(open ? selectedTicket : null)}
      >
        {selectedTicket && (
          <TicketCard
            ticket={selectedTicket}
            onSettle={props.onSettle}
            verificationAction={<TicketVerificationButton ticket={selectedTicket} verifyingId={batchRunning ? "batch" : props.verifyingId} onVerify={props.onVerify} />}
            verifying={batchRunning || !!props.verifyingId}
          />
        )}
      </DetailSheet>
    </div>
  );
}
