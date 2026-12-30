import {
  useDeferredValue,
  useEffect,
  useMemo,
  useRef,
  useState,
  useTransition,
  type MouseEvent,
} from "react";
import { ArrowDownWideNarrow, ChevronDown, RefreshCw, SlidersHorizontal } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { VerificationBadge, VerificationDetails, verificationLabels } from "@/components/lottery/official-verification";
import { useBatchSelection, type BatchSelection } from "./batch-selection";
import { BatchVerification } from "@/components/lottery/batch-verification";
import { DetailSheet } from "@/components/lottery/detail-sheet";
import { LotteryNumberTrend } from "@/components/lottery/lottery-number-trend";
import { NumberBalls } from "@/components/lottery/number-balls";
import type { LotteryDisplayMode } from "@/components/lottery/display-mode-toggle";
import type { LotteryNumberTrendMap, TrendLotteryCode } from "@/hooks/use-lottery-number-trends";
import {
  formatLotteryDateTime,
  formatLotteryDrawDate,
  formatLotteryIssue,
  getLotteryDisplayName,
  lotteryDisplayOptions,
} from "@/lib/lottery-display";
import { cn } from "@/lib/utils";
import type { DrawResult, DrawResultFilters, SettleDraw } from "@/types/lottery";

interface DrawResultsPanelProps {
  displayMode: LotteryDisplayMode;
  items: DrawResult[];
  numberTrends: LotteryNumberTrendMap;
  filters: DrawResultFilters;
  loading: boolean;
  loadingMore: boolean;
  hasMore: boolean;
  total: number;
  completePendingId: string;
  syncPending: boolean;
  onFiltersChange: (filters: DrawResultFilters) => void;
  onLoadMore: () => void;
  onBatchRefresh?: () => Promise<void>;
  onRetryTrend: (lotteryCode: TrendLotteryCode) => void;
  onSettle?: SettleDraw;
  onVerifyDraw: (draw: DrawResult) => Promise<DrawResult | undefined>;
  onSyncIssue: (lotteryCode: string, issue: string) => void;
  onCompleteDraw: (draw: DrawResult) => Promise<DrawResult | undefined>;
}

const sortOptions = [
  { value: "latest", label: "最新开奖" },
  { value: "oldest", label: "最早开奖" },
];

const sourceLabelMap: Record<string, string> = {
  jisuapi: "极速数据",
  official: "官方公告",
};

function formatAmount(value: number) {
  return `¥ ${value.toLocaleString("zh-CN", {
    minimumFractionDigits: 0,
    maximumFractionDigits: 2,
  })}`;
}

function formatPrizeAmount(value: number) {
  return Number.isFinite(value) && value >= 0 ? formatAmount(value) : "-";
}

function hasPrizeLevel(draw: DrawResult, prizeName: string) {
  return draw.prizeDetails.some((item) => item.prizeName.includes(prizeName));
}

function formatDrawPrizeAmount(draw: DrawResult, prizeName: string, amount: number) {
  return hasPrizeLevel(draw, prizeName) ? formatPrizeAmount(amount) : "-";
}

function getSourceLabel(source?: string) {
  if (!source) {
    return "系统同步";
  }

  return sourceLabelMap[source] || source;
}

function formatCount(value: number) {
  return value > 0 ? value.toLocaleString("zh-CN") : "-";
}

function formatDetailValue(value: string | number) {
  if (typeof value === "number") {
    return value > 0 ? formatAmount(value) : "-";
  }
  return value || "-";
}

function DrawInfoItem(props: { label: string; value: string | number }) {
  const { label, value } = props;

  return (
    <div className="rounded-2xl bg-slate-50 px-4 py-3">
      <p className="text-xs text-slate-500">{label}</p>
      <p className="mt-1 text-sm font-semibold text-slate-900">{formatDetailValue(value)}</p>
    </div>
  );
}

function MyDrawResult({ result }: { result: DrawResult["myResult"] }) {
  if (!result) return <span className="text-slate-400">—</span>;
  if (!result.ticketCount) return <span className="text-slate-400">未购票</span>;
  if (result.wonCount) {
    return (
      <div className="whitespace-nowrap font-semibold text-emerald-700">
        已中奖 · {result.prizeAmount > 0 ? formatAmount(result.prizeAmount) : "奖金待公布"}
        {!!result.pendingCount && <p className="text-xs text-slate-500">另有 {result.pendingCount} 张待判奖</p>}
      </div>
    );
  }
  return result.pendingCount
    ? <span className="text-amber-700">待判奖</span>
    : <span className="font-medium text-slate-600">未中奖</span>;
}

function DrawHistoryTable(props: {
  selection?: BatchSelection;
  items: DrawResult[];
  onSelectDraw: (draw: DrawResult) => void;
  onVerify: DrawResultsPanelProps["onVerifyDraw"];
  pendingId: string;
  disabled: boolean;
}) {
  const { items, onSelectDraw } = props;

  return (
    <Card className="border-white/60 bg-white/85 shadow-[0_16px_40px_rgba(15,23,42,0.08)] backdrop-blur">
      <CardContent className="p-0">
        <Table className="min-w-[1180px]">
          <TableHeader>
            <TableRow className="bg-slate-50/80">
              {props.selection && <TableHead className="w-10 pl-4">{props.selection.checkbox("全选当前页期次", props.disabled || !!props.pendingId)}</TableHead>}
              <TableHead className="pl-4">彩种</TableHead>
              <TableHead>期号</TableHead>
              <TableHead>我的中奖情况</TableHead>
              <TableHead>官方核对</TableHead>
              <TableHead>开奖日期</TableHead>
              <TableHead>开奖号码</TableHead>
              <TableHead>一等奖</TableHead>
              <TableHead>二等奖</TableHead>
              <TableHead>来源</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {items.map((item) => (
              <TableRow
                key={item.id}
                className="cursor-pointer"
                onClick={() => onSelectDraw(item)}
              >
                {props.selection && (
                  <TableCell className="w-10 pl-4">
                    {props.selection.checkbox(`选择${getLotteryDisplayName(item.lotteryCode)}第${item.issue}期`, props.disabled || !!props.pendingId, item.id)}
                  </TableCell>
                )}
                <TableCell className="pl-4">
                  <Badge variant="secondary">{getLotteryDisplayName(item.lotteryCode)}</Badge>
                </TableCell>
                <TableCell className="font-medium text-slate-900">
                  <button
                    type="button"
                    className="hover:underline"
                    aria-label={`查看${getLotteryDisplayName(item.lotteryCode)}第${formatLotteryIssue(item.lotteryCode, item.issue)}期开奖详情`}
                  >
                    第 {formatLotteryIssue(item.lotteryCode, item.issue)} 期
                  </button>
                </TableCell>
                <TableCell><MyDrawResult result={item.myResult} /></TableCell>
                <TableCell className="text-slate-600">
                  <div className="flex items-center gap-2">
                    <VerificationBadge result={item} />
                    <Button
                      type="button"
                      size="sm"
                      variant="outline"
                      disabled={props.disabled || !!props.pendingId}
                      onClick={(event) => {
                        event.stopPropagation();
                        void props.onVerify(item);
                      }}
                    >
                      {props.pendingId === item.id ? "处理中…" : item.official ? "再次核对" : "核对"}
                    </Button>
                  </div>
                </TableCell>
                <TableCell className="text-slate-600">
                  {formatLotteryDrawDate(item.drawDate)}
                </TableCell>
                <TableCell className="min-w-[240px]">
                  <NumberBalls
                    redNumbers={item.redNumbers}
                    blueNumbers={item.blueNumbers}
                    compact
                  />
                </TableCell>
                <TableCell className="font-medium text-slate-900">
                  {formatDrawPrizeAmount(item, "一等奖", item.firstPrizeAmount)}
                </TableCell>
                <TableCell className="font-medium text-slate-900">
                  {formatDrawPrizeAmount(item, "二等奖", item.secondPrizeAmount)}
                </TableCell>
                <TableCell className="text-slate-600">{getSourceLabel(item.source)}</TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      </CardContent>
    </Card>
  );
}

function DrawDetailSheet(props: {
  draw: DrawResult | null;
  completePendingId: string;
  onCompleteDraw: (draw: DrawResult) => void;
  onSettle?: SettleDraw;
  onVerify: (draw: DrawResult) => void;
  onOpenChange: (open: boolean) => void;
}) {
  const { draw, completePendingId, onCompleteDraw, onOpenChange } = props;

  return (
    <DetailSheet
      open={Boolean(draw)}
      title="开奖详情"
      rightAction={
        draw ? (
          <Button
            type="button"
            variant="ghost"
            className="h-11 rounded-full px-3 text-sm text-slate-700"
            disabled={completePendingId === draw.id}
            onClick={() => onCompleteDraw(draw)}
          >
            <RefreshCw className="mr-1.5 size-4" />
            {completePendingId === draw.id ? "处理中" : "同步极速数据"}
          </Button>
        ) : undefined
      }
      onOpenChange={onOpenChange}
    >
      {draw ? (
        <div className="space-y-6">
          <div className="space-y-3">
            <div className="flex flex-wrap items-center gap-2">
              <Badge variant="secondary">{getLotteryDisplayName(draw.lotteryCode)}</Badge>
              <MyDrawResult result={draw.myResult} />
              <Badge variant="secondary">
                第 {formatLotteryIssue(draw.lotteryCode, draw.issue)} 期
              </Badge>
            </div>
            <p className="text-sm text-slate-500">{formatLotteryDrawDate(draw.drawDate)} 开奖</p>
          </div>

          <div className="flex flex-wrap items-center gap-3 rounded-[1.4rem] bg-slate-50 px-4 py-4">
            <span className="text-sm font-medium text-slate-700">接口开奖号码</span>
            <NumberBalls redNumbers={draw.redNumbers} blueNumbers={draw.blueNumbers} compact />
          </div>

          <VerificationDetails
            result={draw}
            onSettle={props.onSettle}
            disabled={completePendingId === draw.id}
            action={
              <Button
                type="button"
                variant="outline"
                disabled={completePendingId === draw.id}
                onClick={() => props.onVerify(draw)}
              >
                官方核对
              </Button>
            }
          />

          <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-4">
            <DrawInfoItem
              label="一等奖金额"
              value={formatDrawPrizeAmount(draw, "一等奖", draw.firstPrizeAmount)}
            />
            <DrawInfoItem
              label="二等奖金额"
              value={formatDrawPrizeAmount(draw, "二等奖", draw.secondPrizeAmount)}
            />
            <DrawInfoItem label="销量" value={draw.saleAmount} />
            <DrawInfoItem label="奖池" value={draw.prizePoolAmount} />
            <DrawInfoItem label="来源" value={getSourceLabel(draw.source)} />
            <DrawInfoItem label="同步时间" value={formatLotteryDateTime(draw.createdAt)} />
            <DrawInfoItem label="更新时间" value={formatLotteryDateTime(draw.updatedAt)} />
            <DrawInfoItem label="记录 ID" value={draw.id} />
          </div>

          <div className="rounded-[1.4rem] border border-slate-200 bg-white">
            <div className="border-b border-slate-100 px-4 py-3">
              <p className="text-sm font-semibold text-slate-900">奖级明细</p>
            </div>
            <Table>
              <TableHeader>
                <TableRow className="bg-slate-50/80">
                  <TableHead className="pl-4">奖级</TableHead>
                  <TableHead>中奖条件</TableHead>
                  <TableHead>中奖注数</TableHead>
                  <TableHead className="pr-4">单注奖金</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {draw.prizeDetails.length > 0 ? (
                  draw.prizeDetails.map((item) => (
                    <TableRow key={item.id}>
                      <TableCell className="pl-4 font-medium text-slate-900">
                        {item.prizeName || "-"}
                      </TableCell>
                      <TableCell className="text-slate-600">{item.prizeRule || "-"}</TableCell>
                      <TableCell className="text-slate-600">
                        {formatCount(item.winnerCount)}
                      </TableCell>
                      <TableCell className="pr-4 font-medium text-slate-900">
                        {formatAmount(item.singleBonus)}
                      </TableCell>
                    </TableRow>
                  ))
                ) : (
                  <TableRow>
                    <TableCell colSpan={4} className="py-8 text-center text-sm text-slate-500">
                      暂无奖级明细
                    </TableCell>
                  </TableRow>
                )}
              </TableBody>
            </Table>
          </div>

          {draw.rawPayload ? (
            <div className="rounded-[1.4rem] border border-slate-200 bg-slate-950 p-4">
              <p className="text-sm font-semibold text-white">原始数据</p>
              <pre className="mt-3 max-h-72 overflow-auto whitespace-pre-wrap break-words text-xs leading-5 text-slate-200">
                {draw.rawPayload}
              </pre>
            </div>
          ) : null}
        </div>
      ) : null}
    </DetailSheet>
  );
}

export function DrawResultsPanel(props: DrawResultsPanelProps) {
  const {
    displayMode,
    items,
    numberTrends,
    filters,
    loading,
    loadingMore,
    hasMore,
    total,
    completePendingId,
    syncPending,
    onFiltersChange,
    onLoadMore,
    onRetryTrend,
    onSyncIssue,
    onCompleteDraw,
  } = props;
  const [selectedDraw, setSelectedDraw] = useState<DrawResult | null>(null);
  const [viewMode, setViewMode] = useState<"trend" | "list">("trend");
  const selection = useBatchSelection(items.map((item) => item.id), JSON.stringify([displayMode, filters]));
  const [batchRunning, setBatchRunning] = useState(false);
  const [filtersOpen, setFiltersOpen] = useState(false);
  const [syncLotteryCode, setSyncLotteryCode] = useState("");
  const [syncIssue, setSyncIssue] = useState("");
  const loadMoreTriggerRef = useRef<HTMLDivElement>(null);
  const [, startTransition] = useTransition();
  const deferredFilters = useDeferredValue(filters);
  const selectedDrawID = selectedDraw?.id;
  const showTrend = displayMode === "web" && viewMode === "trend";
  const hasActiveFilters = Boolean(
    deferredFilters.lotteryCode ||
    deferredFilters.issue ||
    deferredFilters.drawDate ||
    deferredFilters.verificationStatus ||
    deferredFilters.sort !== "latest"
  );
  const activeFilterLabels = useMemo(() => {
    const labels: string[] = [];
    if (deferredFilters.lotteryCode) {
      labels.push(getLotteryDisplayName(deferredFilters.lotteryCode));
    }
    if (deferredFilters.issue) {
      labels.push(`第 ${deferredFilters.issue} 期`);
    }
    if (deferredFilters.verificationStatus) {
      labels.push(verificationLabels[deferredFilters.verificationStatus]);
    }
    if (deferredFilters.drawDate) {
      labels.push(`${deferredFilters.drawDate} 开奖`);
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
    if (!selectedDrawID) {
      return;
    }
    const updatedDraw = items.find((item) => item.id === selectedDrawID);
    if (updatedDraw) {
      setSelectedDraw(updatedDraw);
    }
  }, [items, selectedDrawID]);

  useEffect(() => {
    const target = loadMoreTriggerRef.current;
    if (showTrend || batchRunning || !target || !hasMore || loading || loadingMore) {
      return;
    }

    const observer = new IntersectionObserver(
      (entries) => {
        if (entries.some((entry) => entry.isIntersecting)) {
          onLoadMore();
        }
      },
      { rootMargin: "160px 0px" }
    );

    observer.observe(target);
    return () => observer.disconnect();
  }, [batchRunning, hasMore, loading, loadingMore, onLoadMore, showTrend]);

  useEffect(() => {
    if (hasActiveFilters) {
      setFiltersOpen(true);
    }
  }, [hasActiveFilters]);

  async function refreshDetail(draw: DrawResult, refresh: DrawResultsPanelProps["onVerifyDraw"]) {
    const updated = await refresh(draw);
    if (updated) {
      setSelectedDraw((current) => current?.id === updated.id ? updated : current);
    }
  }

  function updateFilters(nextFilters: DrawResultFilters) {
    startTransition(() => {
      onFiltersChange(nextFilters);
    });
  }

  function handleClearFilters(event: MouseEvent<HTMLButtonElement>) {
    event.stopPropagation();
    updateFilters({
      lotteryCode: "",
      issue: "",
      drawDate: "",
      sort: "latest",
    });
  }

  function handleSyncIssue() {
    const lotteryCode = syncLotteryCode.trim();
    const issue = syncIssue.trim();
    if (!lotteryCode || !issue || syncPending) {
      return;
    }
    onSyncIssue(lotteryCode, issue);
  }

  return (
    <div className="space-y-6">
      <section className="min-w-0 rounded-[1.6rem] border border-white/60 bg-white/88 p-4 shadow-[0_16px_40px_rgba(15,23,42,0.08)] backdrop-blur">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <div className="flex items-center gap-2">
            <Badge className="bg-slate-900 text-white hover:bg-slate-900">开奖</Badge>
            <h2 className="text-base font-semibold text-slate-950">
              {showTrend ? "号码走势" : "历史列表"}
            </h2>
            <span className="text-xs text-slate-500">
              {showTrend ? "最近 50 期" : `${total} 期`}
            </span>
          </div>
          {props.onBatchRefresh && (
            <BatchVerification
              key={JSON.stringify(filters)}
              selection={selection}
              filters={filters}
              scopeLabel={`开奖列表 · ${activeFilterLabels.join(" · ") || "全部历史开奖"} · 共 ${total} 期`}
              running={batchRunning}
              onRunningChange={setBatchRunning}
              disabled={loading || loadingMore || syncPending || !!completePendingId || !total}
              onRefresh={props.onBatchRefresh}
            />
          )}
          <fieldset disabled={batchRunning} className="flex min-w-0 flex-wrap items-center gap-2">
            {displayMode === "web" ? (
              <div className="flex items-center rounded-full border border-slate-200 bg-slate-100 p-1">
                <button
                  type="button"
                  aria-pressed={viewMode === "trend"}
                  className={cn(
                    "rounded-full px-4 py-1.5 text-sm font-medium transition",
                    viewMode === "trend"
                      ? "bg-slate-950 text-white shadow-sm"
                      : "text-slate-500 hover:text-slate-900"
                  )}
                  onClick={() => setViewMode("trend")}
                >
                  号码走势
                </button>
                <button
                  type="button"
                  aria-pressed={viewMode === "list"}
                  className={cn(
                    "rounded-full px-4 py-1.5 text-sm font-medium transition",
                    viewMode === "list"
                      ? "bg-white text-slate-950 shadow-sm"
                      : "text-slate-500 hover:text-slate-900"
                  )}
                  onClick={() => setViewMode("list")}
                >
                  开奖列表
                </button>
              </div>
            ) : null}
            {!showTrend && hasActiveFilters && !filtersOpen ? (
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
            {!showTrend ? (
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
            ) : null}
          </fieldset>
        </div>

        <fieldset disabled={batchRunning} className="min-w-0">
        {!showTrend ? (
          <div className="mt-4 rounded-[1.25rem] border border-slate-200 bg-slate-50/90 p-3">
            <div className="flex flex-wrap items-center gap-3">
              <div className="min-w-[180px] flex-1">
                <select
                  className="h-11 w-full rounded-2xl border border-slate-200 bg-white px-4 text-sm text-slate-700 outline-none transition focus:border-slate-400"
                  value={syncLotteryCode}
                  onChange={(event) => setSyncLotteryCode(event.target.value)}
                >
                  <option value="">选择彩票类型</option>
                  {lotteryDisplayOptions.map((item) => (
                    <option key={item.code} value={item.code}>
                      {item.name}
                    </option>
                  ))}
                </select>
              </div>
              <div className="min-w-[180px] flex-1">
                <input
                  className="h-11 w-full rounded-2xl border border-slate-200 bg-white px-4 text-sm text-slate-700 outline-none transition placeholder:text-slate-400 focus:border-slate-400"
                  value={syncIssue}
                  placeholder="输入期号，如 2026048"
                  onChange={(event) => setSyncIssue(event.target.value)}
                />
              </div>
              <Button
                type="button"
                variant="secondary"
                className="h-11 rounded-2xl px-5"
                disabled={syncPending || !syncLotteryCode || !syncIssue.trim()}
                onClick={handleSyncIssue}
              >
                {syncPending ? "同步中..." : "同步开奖"}
              </Button>
            </div>
            <p className="mt-2 text-xs text-slate-500">
              同步仅更新极速数据。可在开奖列表或详情中手动核对。
            </p>
          </div>
        ) : null}

        {!showTrend && filtersOpen ? (
          <div className="mt-4 space-y-3">
            <div className="grid gap-3 md:grid-cols-3 xl:grid-cols-5">
              <select
                aria-label="官方核对状态"
                className="h-11 rounded-2xl border border-slate-200 bg-white px-4 text-sm text-slate-700"
                value={filters.verificationStatus ?? ""}
                onChange={(event) => updateFilters({
                  ...filters,
                  verificationStatus: (event.target.value || undefined) as DrawResultFilters["verificationStatus"],
                })}
              >
                <option value="">全部核对状态</option>
                {Object.entries(verificationLabels).map(([value, label]) => (
                  <option key={value} value={value}>{label}</option>
                ))}
              </select>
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

              <input
                className="h-11 rounded-2xl border border-slate-200 bg-white px-4 text-sm text-slate-700 outline-none transition placeholder:text-slate-400 focus:border-slate-400"
                value={filters.issue}
                placeholder="按期号筛选"
                onChange={(event) => updateFilters({ ...filters, issue: event.target.value })}
              />

              <input
                type="date"
                className="h-11 rounded-2xl border border-slate-200 bg-white px-4 text-sm text-slate-700 outline-none transition focus:border-slate-400"
                value={filters.drawDate}
                onChange={(event) => updateFilters({ ...filters, drawDate: event.target.value })}
              />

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

            <div className="flex items-center justify-end">
              {hasActiveFilters ? (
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

      {showTrend ? (
        <LotteryNumberTrend trends={numberTrends} onRetry={onRetryTrend} />
      ) : loading ? (
        <Card className="border-white/60 bg-white/85 backdrop-blur">
          <CardContent className="py-14 text-center text-sm text-slate-500">
            开奖历史加载中...
          </CardContent>
        </Card>
      ) : items.length > 0 ? (
        <>
          <DrawHistoryTable
            selection={props.onBatchRefresh && displayMode === "web" ? selection : undefined}
            items={items}
            onSelectDraw={setSelectedDraw}
            onVerify={props.onVerifyDraw}
            pendingId={completePendingId}
            disabled={batchRunning || loadingMore}
          />

          <div ref={loadMoreTriggerRef} className="space-y-3">
            <p className="text-center text-sm text-slate-500">
              已加载 {items.length} / {total} 期
            </p>
            {hasMore ? (
              <div className="flex justify-center">
                <Button
                  type="button"
                  variant="secondary"
                  className="h-11 rounded-2xl px-6"
                  disabled={loadingMore || batchRunning}
                  onClick={onLoadMore}
                >
                  {loadingMore ? "加载中..." : "加载更多"}
                </Button>
              </div>
            ) : null}
          </div>
        </>
      ) : (
        <Card className="border-white/60 bg-white/85 backdrop-blur">
          <CardContent className="py-14 text-center text-sm text-slate-500">
            当前筛选条件下没有历史开奖记录。
          </CardContent>
        </Card>
      )}

      <DrawDetailSheet
        draw={selectedDraw}
        completePendingId={batchRunning && selectedDraw ? selectedDraw.id : completePendingId}
        onSettle={props.onSettle && (async (id, request) => {
          const result = await props.onSettle?.(id, request);
          if (result) setSelectedDraw((current) => current?.id === id ? result.draw : current);
          return result;
        })}
        onCompleteDraw={(draw) => void refreshDetail(draw, onCompleteDraw)}
        onVerify={(draw) => void refreshDetail(draw, props.onVerifyDraw)}
        onOpenChange={(open) => setSelectedDraw(open ? selectedDraw : null)}
      />
    </div>
  );
}
