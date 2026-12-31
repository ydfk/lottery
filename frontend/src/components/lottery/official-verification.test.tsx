import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { vi } from "vitest";
import { HistoryPanel } from "@/components/lottery/history-panel";
import { hasOutcomeConflict, VerificationDetails, verificationText } from "@/components/lottery/official-verification";
import { getTicketHistory } from "@/lib/api/methods/lottery";
import type { Ticket } from "@/types/lottery";

const official = {
  source: "中国福彩网",
  checkedAt: "2026-08-01T21:36:03.234567891+08:00",
  redNumbers: "01,02,03,04,05,06",
  blueNumbers: "07",
  refreshFailed: false,
  differences: ["开奖号码不同"],
  prizes: { 六等奖: { winnerCount: 300, singleBonus: 5 } },
};
const ticket: Ticket = {
  id: "my-ticket",
  drawId: "my-draw",
  lotteryCode: "ssq",
  issue: "2026088",
  status: "not_won",
  costAmount: 4,
  prizeAmount: 0,
  purchasedAt: official.checkedAt,
  recognizedText: "",
  imageUrl: "",
  entries: [],
  verificationStatus: "mismatch",
  official,
  officialTicket: { jisu: { isWinning: false, prizeAmount: 0 }, different: true, isWinning: true, prizeAmount: 10, prizeNames: ["六等奖"] },
};

test("票据详情展示复算金额，按开奖 ID 结算且携带当前票据 ID", async () => {
  const user = userEvent.setup();
  const confirm = vi.spyOn(window, "confirm").mockReturnValue(true);
  const onSettle = vi.fn();
  try {
    render(<VerificationDetails result={ticket} onSettle={onSettle} />);
    expect(screen.getByText(/六等奖 · ¥ 10.00/)).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "以官方为准" }));
    expect(confirm).toHaveBeenCalledWith(expect.stringContaining("本期全部票据和推荐"));
    expect(onSettle).toHaveBeenCalledWith("my-draw", {
      source: "official",
      checkedAt: official.checkedAt,
      ticketId: "my-ticket",
    });
  } finally {
    confirm.mockRestore();
  }
});

test("补全后显示官方来源，按奖级顺序展示明细", () => {
  const prize = { singleBonus: 5, winnerCount: 3 };
  const completed = {
    ...official, differences: [], supplementedPrizes: ["一等奖", "二等奖", "三等奖"],
    prizes: { 一等奖: prize, 三等奖: prize, 二等奖: prize },
  };
  render(<VerificationDetails result={{ ...ticket, verificationStatus: "matched", officialTicket: undefined, official: completed }} />);
  expect(screen.getByText("开奖号码一致")).toBeVisible();
  expect(screen.queryByText("奖级待补全")).not.toBeInTheDocument();
  expect(screen.getAllByText(/^[一二三]等奖$/).map((node) => node.textContent)).toEqual(["一等奖", "二等奖", "三等奖"]);
});

test("双方都未中奖时折叠奖级差异，命中或号码不同则仍然提示", () => {
  const result = {
    ...ticket,
    official: { ...official, prizeOnlyDifference: true, differences: ["接口缺少奖级：一等奖"] },
    officialTicket: { jisu: { isWinning: false, prizeAmount: 0 }, different: false, isWinning: false, prizeAmount: 0, prizeNames: [] },
  };
  render(<VerificationDetails result={result} />);
  expect(screen.getByText("一致 · 均未中奖")).toBeVisible();
  expect(screen.getByText(/按官方数据复算 · 未中奖/)).toBeVisible();
  expect(screen.getByText(/接口缺少奖级/)).not.toBeVisible();
  expect(hasOutcomeConflict(result)).toBe(false);
  expect(hasOutcomeConflict({ ...result, official })).toBe(true);
  expect(verificationText(ticket)).toContain("中奖不一致 · 极速未中奖 / 官方中奖 ¥ 10.00");
  expect(verificationText({ ...result, verificationStatus: "partial", officialTicket: undefined,
    myResult: { ticketCount: 1, wonCount: 0, pendingCount: 0, prizeAmount: 0,
      official: { isWinning: true, different: true, prizeNames: ["六等奖"] } },
  })).toContain("官方中奖，奖金待确认");
});

test("刷新失败时保留恢复入口并阻止采用失效公告", () => {
  const settlement = { ...official, changed: true };
  const stale = { ...ticket, settlement, official: { ...official, refreshFailed: true } };
  render(<VerificationDetails result={stale} onSettle={vi.fn()} />);
  expect(screen.getByRole("alert")).toHaveTextContent("本次查询失败");
  expect(screen.queryByRole("button", { name: "采用最新公告" })).not.toBeInTheDocument();
  expect(screen.getByRole("button", { name: "恢复接口结算" })).toBeEnabled();
});

test("历史票据的待核对入口使用开奖 ID，不触发重判或结算", async () => {
  const user = userEvent.setup();
  const onVerify = vi.fn();
  const onRecheckTicket = vi.fn();
  const onSettle = vi.fn();
  const item = {
    ...ticket,
    verificationStatus: undefined,
    official: undefined,
    officialTicket: undefined,
    drawRedNumbers: "01,02,03,04,05,06",
    drawBlueNumbers: "07",
  };
  const props = {
    displayMode: "web" as const,
    tickets: [item],
    filters: { lotteryCode: "", status: "", sort: "latest" },
    page: 1,
    pageSize: 20,
    total: 1,
    loading: false,
    loadingMore: false,
    hasMore: false,
    recheckPending: false,
    deletePending: false,
    verifyingId: "",
    onBatchRefresh: vi.fn(),
    onVerify,
    onSettle,
    onRecheckTicket,
    onFiltersChange: vi.fn(),
    onPageChange: vi.fn(),
    onLoadMore: vi.fn(),
    onImportTickets: vi.fn(),
    onOpenRecord: vi.fn(),
    onSelectTicket: vi.fn(),
    onEditTicket: vi.fn(),
    onDeleteTicket: vi.fn(),
  };
  const view = render(<HistoryPanel {...props} selectedTicket={null} />);
  expect(screen.getByRole("button", { name: "批量核对" })).toBeEnabled();
  for (const displayMode of ["web", "app"] as const) {
    const filters = { ...props.filters, lotteryCode: "ssq", status: "won" };
    view.rerender(<HistoryPanel {...props} filters={filters} displayMode={displayMode} selectedTicket={null} />);
    await user.click(screen.getByRole("button", { name: "只看不一致", pressed: false }));
    expect(props.onFiltersChange).toHaveBeenLastCalledWith({ ...filters, mismatchOnly: true });
    view.rerender(<HistoryPanel {...props} displayMode={displayMode} filters={{ ...filters, mismatchOnly: true }} selectedTicket={null} />);
    await user.click(screen.getByRole("button", { name: "只看不一致", pressed: true }));
    expect(props.onFiltersChange).toHaveBeenLastCalledWith({ ...filters, mismatchOnly: false });
  }
  view.rerender(<HistoryPanel {...props} selectedTicket={null} />);
  expect(screen.getByText("待核对")).toBeInTheDocument();
  await user.click(screen.getByRole("button", { name: "核对" }));
  expect(onVerify).toHaveBeenCalledWith("my-draw", "my-ticket");
  view.rerender(
    <HistoryPanel {...props} selectedTicket={{ ...item, verificationMessage: "请核实票面期号" }} />
  );
  expect(await screen.findByText("请核实票面期号")).toBeInTheDocument();
  await user.click(screen.getByRole("button", { name: "核对" }));
  expect(onVerify).toHaveBeenCalledTimes(2);
  expect(onRecheckTicket).not.toHaveBeenCalled();
  expect(onSettle).not.toHaveBeenCalled();

  const request = vi.fn().mockImplementation(async (url: string) => new Response(JSON.stringify({
    flag: true,
    data: url.includes("verification-batches")
      ? [{ ids: ["my-draw", "other-draw"] }]
      : { notWon: 1, applied: 1 },
  })));
  vi.stubGlobal("fetch", request);
  try {
    view.rerender(<HistoryPanel {...props} filters={{ ...props.filters, mismatchOnly: true }} selectedTicket={null} tickets={[item, { ...item, id: "second" },
      { ...item, id: "third", issue: "2026089", drawId: "other-draw" }]} />);
    await user.click(screen.getByRole("checkbox", { name: "全选当前页期次" }));
    await user.click(screen.getByRole("checkbox", { name: /2026089/ }));
    expect(screen.getAllByRole("checkbox", { checked: true })).toHaveLength(2);
    await user.click(screen.getByRole("button", { name: "批量核对" }));
    expect(await screen.findByText(/已完成 1 \/ 1 期.*未中奖 1 期/)).toBeVisible();
    expect(request.mock.calls[0][0]).toContain("purchasedOnly=true");
    expect(request.mock.calls[0][0]).toContain("mismatchOnly=true");
    expect(JSON.parse(request.mock.calls[1][1].body)).toEqual({ ids: ["my-draw"], applyOfficial: true });
    expect(props.onBatchRefresh).toHaveBeenCalledOnce();
  } finally {
    vi.unstubAllGlobals();
  }
});

test("错期显示双方期号，取消不改号，确认时携带公告时间和官方期号", async () => {
  const user = userEvent.setup();
  const confirm = vi.spyOn(window, "confirm").mockReturnValueOnce(false).mockReturnValueOnce(true);
  const onSettle = vi.fn();
  const result = {
    ...ticket,
    issue: "2026152",
    official: { ...official, correctedIssue: "2026150", correctionDate: "2026-12-29" },
  };
  try {
    render(<VerificationDetails result={result} onSettle={onSettle} />);
    const button = screen.getByRole("button", { name: "以官方为准" });
    await user.click(button);
    expect(confirm).toHaveBeenCalledWith(expect.stringMatching(/2026152[\s\S]*2026-12-29.*2026150/));
    expect(onSettle).not.toHaveBeenCalled();
    await user.click(button);
    expect(onSettle).toHaveBeenCalledWith("my-draw", {
      source: "official", checkedAt: official.checkedAt, correctedIssue: "2026150", ticketId: ticket.id,
    });
  } finally {
    confirm.mockRestore();
  }
});

test("已经采用官方结果的票据仍优先展示两方中奖差异", () => {
  const settled = { ...ticket, settlement: { ...official, changed: false } };
  render(<VerificationDetails result={settled} />);
  expect(screen.getByText("中奖不一致 · 极速未中奖 / 官方中奖 ¥ 10.00")).toBeVisible();
  expect(screen.getByText(/统计已采用官方结果/)).toBeVisible();
  const verified = { ...settled, verificationStatus: "matched" as const };
  const trial = { ...ticket.officialTicket!, jisu: { isWinning: true, prizeAmount: 15 } };
  expect(verificationText({ ...verified, officialTicket: { ...trial, amountDifferent: true } }))
    .toBe("金额不一致 · 极速中奖 ¥ 15.00 / 官方中奖 ¥ 10.00");
  expect(verificationText({ ...verified, officialTicket: { ...trial, different: false, prizeAmount: 15 } }))
    .toBe("一致 · 均中奖 ¥ 15.00");
  expect(verificationText({ ...verified, officialTicket: { ...trial, different: false, jisu: { isWinning: true } } }))
    .toContain("极速中奖，奖金待确认 / 官方中奖 ¥ 10.00");
});

test("历史翻页携带差异筛选，取消后恢复普通查询", async () => {
  const request = vi.fn(async (_url: string) => new Response(JSON.stringify({ flag: true, data: { items: [] } })));
  vi.stubGlobal("fetch", request);
  try {
    const filters = { lotteryCode: "dlt", status: "won", sort: "latest" };
    await getTicketHistory(2, 20, { ...filters, mismatchOnly: true });
    expect(request.mock.calls[0][0]).toContain("page=2");
    expect(request.mock.calls[0][0]).toContain("mismatchOnly=true");
    await getTicketHistory(1, 20, filters);
    expect(request.mock.calls[1][0]).not.toContain("mismatchOnly");
  } finally {
    vi.unstubAllGlobals();
  }
});
