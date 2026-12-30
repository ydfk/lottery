import { render, screen } from "@testing-library/react";
import { vi } from "vitest";
import userEvent from "@testing-library/user-event";
import { DrawResultsPanel } from "./draw-results-panel";
import type { LotteryNumberTrendMap } from "@/hooks/use-lottery-number-trends";
import type { DrawResult } from "@/types/lottery";

const emptyTrends: LotteryNumberTrendMap = {
  ssq: {
    draws: [],
    latestRecommendation: null,
    loading: false,
    error: "",
  },
  dlt: {
    draws: [],
    latestRecommendation: null,
    loading: false,
    error: "",
  },
};

const draw: DrawResult = {
  id: "draw-1",
  createdAt: "2026-08-03T10:00:00Z",
  updatedAt: "2026-08-03T10:00:00Z",
  lotteryCode: "ssq",
  issue: "2026080",
  drawDate: "2026-08-03",
  redNumbers: "01,02,03,04,05,06",
  blueNumbers: "07",
  saleAmount: 0,
  prizePoolAmount: 0,
  firstPrizeAmount: 0,
  secondPrizeAmount: 0,
  source: "jisuapi",
  rawPayload: "",
  prizeDetails: [],
};

test("defaults to trend view and keeps the existing draw list available", async () => {
  const user = userEvent.setup();

  render(
    <DrawResultsPanel
      displayMode="web"
      items={[]}
      numberTrends={emptyTrends}
      filters={{ lotteryCode: "", issue: "", drawDate: "", sort: "latest" }}
      loading={false}
      loadingMore={false}
      hasMore={false}
      total={0}
      completePendingId=""
      syncPending={false}
      onFiltersChange={() => undefined}
      onLoadMore={() => undefined}
      onRetryTrend={() => undefined}
      onSyncIssue={() => undefined}
      onVerifyDraw={async () => undefined}
      onCompleteDraw={async () => undefined}
    />
  );

  expect(screen.getByRole("button", { name: "号码走势" })).toHaveAttribute("aria-pressed", "true");
  expect(screen.getByText("当前彩种暂无可展示的开奖记录或推荐号码。")).toBeInTheDocument();

  await user.click(screen.getByRole("button", { name: "开奖列表" }));

  expect(screen.getByText("当前筛选条件下没有历史开奖记录。")).toBeInTheDocument();
  expect(screen.getByRole("button", { name: "筛选" })).toBeInTheDocument();
  await user.click(screen.getByRole("button", { name: "同步开奖" }));
  expect(screen.getByText(/同步仅更新极速数据/)).toBeInTheDocument();
});

test("does not expose trend view in app display mode", () => {
  render(
    <DrawResultsPanel
      displayMode="app"
      items={[]}
      numberTrends={emptyTrends}
      filters={{ lotteryCode: "", issue: "", drawDate: "", sort: "latest" }}
      loading={false}
      loadingMore={false}
      hasMore={false}
      total={0}
      completePendingId=""
      syncPending={false}
      onFiltersChange={() => undefined}
      onLoadMore={() => undefined}
      onRetryTrend={() => undefined}
      onSyncIssue={() => undefined}
      onVerifyDraw={async () => undefined}
      onCompleteDraw={async () => undefined}
    />
  );

  expect(screen.queryByRole("button", { name: "号码走势" })).not.toBeInTheDocument();
  expect(screen.getByText("当前筛选条件下没有历史开奖记录。")).toBeInTheDocument();
});

test("opens the shared detail sheet from the whole draw row", async () => {
  const user = userEvent.setup();
  const lost = { ticketCount: 1, wonCount: 0, pendingCount: 0, prizeAmount: 0 };

  render(
    <DrawResultsPanel
      displayMode="app"
      items={[
        { ...draw, myResult: lost },
        { ...draw, id: "draw-2", issue: "2026079", myResult: { ...lost, ticketCount: 0 } },
        { ...draw, id: "draw-3", issue: "2026078", myResult: { ...lost, pendingCount: 1 } },
      ]}
      numberTrends={emptyTrends}
      filters={{ lotteryCode: "", issue: "", drawDate: "", sort: "latest" }}
      loading={false}
      loadingMore={false}
      hasMore={false}
      total={3}
      completePendingId=""
      syncPending={false}
      onFiltersChange={() => undefined}
      onLoadMore={() => undefined}
      onRetryTrend={() => undefined}
      onSyncIssue={() => undefined}
      onVerifyDraw={async () => undefined}
      onCompleteDraw={async () => undefined}
    />
  );

  expect(screen.getByText("未中奖")).toBeVisible();
  expect(screen.getByText("未购票")).toBeVisible();
  expect(screen.getByText("待判奖")).toBeVisible();
  expect(screen.queryByRole("button", { name: "同步极速数据" })).not.toBeInTheDocument();
  expect(screen.queryByRole("button", { name: "详情" })).not.toBeInTheDocument();

  await user.click(screen.getByRole("button", { name: /查看.*双色球第2026080期开奖详情/ }));

  expect(screen.getByText("开奖详情")).toBeInTheDocument();
  expect(screen.getByRole("button", { name: "返回" })).toBeInTheDocument();
  expect(screen.getByRole("button", { name: "同步极速数据" })).toBeInTheDocument();
});

test("筛选差异并独立核对，列表移除后详情仍展示本次结果", async () => {
  const user = userEvent.setup();
  const change = vi.fn();
  const verify = vi.fn(async () => ({
    ...draw,
    verificationStatus: "matched" as const,
    official: {
      source: "中国福彩网",
      checkedAt: draw.updatedAt,
      redNumbers: draw.redNumbers,
      blueNumbers: "07",
      differences: [],
      refreshFailed: false,
      prizes: {},
    },
  }));
  const props = {
    displayMode: "web" as const,
    numberTrends: emptyTrends,
    filters: { lotteryCode: "", issue: "", drawDate: "", sort: "latest" },
    loading: false,
    loadingMore: false,
    hasMore: false,
    total: 1,
    completePendingId: "",
    syncPending: false,
    onFiltersChange: change,
    onLoadMore: vi.fn(),
    onRetryTrend: vi.fn(),
    onSyncIssue: vi.fn(),
    onCompleteDraw: vi.fn(),
    onVerifyDraw: verify,
  };
  const item = { ...draw, verificationStatus: "mismatch" as const };
  const view = render(<DrawResultsPanel {...props} items={[item]} />);
  await user.click(screen.getByRole("button", { name: "开奖列表" }));
  await user.click(screen.getByRole("button", { name: "筛选" }));
  await user.selectOptions(screen.getByLabelText("官方核对状态"), "mismatch");
  expect(change).toHaveBeenCalledWith({ ...props.filters, verificationStatus: "mismatch" });
  await user.click(screen.getByRole("button", { name: /查看.*双色球第2026080期开奖详情/ }));
  await user.click(screen.getByRole("button", { name: "官方核对" }));
  expect(verify).toHaveBeenCalledWith(item);
  expect(props.onCompleteDraw).not.toHaveBeenCalled();
  view.rerender(<DrawResultsPanel {...props} items={[]} />);
  expect(await screen.findByText(/中国福彩网/)).toBeInTheDocument();
});

test("官方结算需要确认，采用后可恢复接口结算", async () => {
  const user = userEvent.setup();
  const confirm = vi.spyOn(window, "confirm").mockReturnValueOnce(false).mockReturnValue(true);
  const official = {
    source: "中国福彩网",
    checkedAt: draw.updatedAt,
    redNumbers: draw.redNumbers,
    blueNumbers: "09",
    differences: ["开奖号码不同"],
    refreshFailed: false,
    prizes: { 六等奖: { winnerCount: 500, singleBonus: 5 } },
  };
  const item = { ...draw, official, verificationStatus: "mismatch" as const };
  const settlement = { ...official, changed: false };
  const onSettle = vi
    .fn()
    .mockResolvedValueOnce({ draw: { ...item, settlement } })
    .mockResolvedValueOnce({ draw: item });
  try {
    render(
      <DrawResultsPanel
        displayMode="app"
        numberTrends={emptyTrends}
        filters={{ lotteryCode: "", issue: "", drawDate: "", sort: "latest" }}
        loading={false}
        loadingMore={false}
        hasMore={false}
        total={1}
        completePendingId=""
        syncPending={false}
        onFiltersChange={vi.fn()}
        onLoadMore={vi.fn()}
        onRetryTrend={vi.fn()}
        onSyncIssue={vi.fn()}
        onCompleteDraw={vi.fn()}
        onVerifyDraw={vi.fn()}
        items={[item]}
        onSettle={onSettle}
      />
    );
    await user.click(screen.getByRole("button", { name: /查看.*双色球第2026080期开奖详情/ }));
    const adopt = screen.getByRole("button", { name: "以官方为准" });
    await user.click(adopt);
    expect(onSettle).not.toHaveBeenCalled();
    await user.click(adopt);
    expect(onSettle).toHaveBeenCalledWith(draw.id, {
      source: "official",
      checkedAt: official.checkedAt,
    });
    expect(await screen.findByText(/统计已采用官方结果/)).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "恢复接口结算" }));
    expect(onSettle).toHaveBeenLastCalledWith(draw.id, { source: "jisuapi" });
    expect(await screen.findByRole("button", { name: "以官方为准" })).toBeEnabled();
  } finally {
    confirm.mockRestore();
  }
});

test("待核对列表可直接核对，并可按筛选条件批量核对未加载的记录", async () => {
  const user = userEvent.setup();
  const purchased = { ...draw, myResult: { ticketCount: 2, wonCount: 1, pendingCount: 0, prizeAmount: 15 } };
  const verify = vi.fn().mockResolvedValue(draw);
  const refresh = vi.fn().mockResolvedValue(undefined);
  const filters = { lotteryCode: "ssq", issue: "", drawDate: "", sort: "latest", verificationStatus: "pending" as const };
  const confirm = vi.spyOn(window, "confirm").mockReturnValueOnce(false).mockReturnValue(true);
  const response = (data: unknown) => new Response(JSON.stringify({ flag: true, data }));
  const request = vi.fn().mockImplementation(async (url: string) => url.includes("verification-batches")
    ? response([{ ids: [draw.id, "unloaded"] }])
    : response({ winningConflicts: 1, conflicts: [{ lotteryCode: "ssq", issue: "2026080",
        trial: { jisu: { isWinning: false, prizeAmount: 0 }, isWinning: true, different: true, prizeAmount: 15 } }],
        won: 1, notWon: 0, matched: 1, mismatch: 1, applied: 1, corrected: 1, notApplied: 0, skipped: 0, partial: 0, unavailable: 0 }));
  vi.stubGlobal("fetch", request);
  try {
    render(
      <DrawResultsPanel
        displayMode="web"
        items={[purchased]}
        numberTrends={emptyTrends}
        filters={filters}
        loading={false}
        loadingMore={false}
        hasMore={false}
        total={2}
        completePendingId=""
        syncPending={false}
        onFiltersChange={vi.fn()}
        onLoadMore={vi.fn()}
        onRetryTrend={vi.fn()}
        onSyncIssue={vi.fn()}
        onVerifyDraw={verify}
        onBatchRefresh={refresh}
        onCompleteDraw={vi.fn()}
      />
    );
    expect(screen.getByRole("button", { name: "批量核对" })).toBeEnabled();
    await user.click(screen.getByRole("button", { name: "开奖列表" }));
    expect(screen.getByText("已中奖 · ¥ 15")).toBeVisible();
    await user.click(screen.getByRole("button", { name: "核对" }));
    expect(verify).toHaveBeenCalledWith(purchased);
    expect(screen.queryByText("开奖详情")).not.toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "批量核对" }));
    expect(confirm).not.toHaveBeenCalled();
    expect(request.mock.calls[0][0]).toContain("lotteryCode=ssq");
    expect(request.mock.calls[0][0]).toContain("verificationStatus=pending");
    expect(await screen.findByText(/已完成 2 \/ 2 期.*官方已中奖 1 期 · 未中奖 0 期.*更正期号 1 期/)).toBeInTheDocument();
    expect(screen.getByText(/2026080 · 中奖不一致 · 极速未中奖 \/ 官方中奖 ¥ 15.00/)).toBeVisible();
    expect(request).toHaveBeenCalledTimes(2);
    expect(request.mock.calls[1][1].body).toBe(JSON.stringify({ ids: [draw.id, "unloaded"], applyOfficial: true }));
    expect(refresh).toHaveBeenCalledOnce();
  } finally {
    confirm.mockRestore();
    vi.unstubAllGlobals();
  }
});
