import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { vi } from "vitest";
import { HistoryPanel } from "@/components/lottery/history-panel";
import { VerificationDetails } from "@/components/lottery/official-verification";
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
  officialTicket: { different: true, isWinning: true, prizeAmount: 10, prizeNames: ["六等奖"] },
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
  expect(screen.getByText("官方已补全")).toBeVisible();
  expect(screen.queryByText("奖级待补全")).not.toBeInTheDocument();
  expect(screen.getAllByText(/^[一二三]等奖$/).map((node) => node.textContent)).toEqual(["一等奖", "二等奖", "三等奖"]);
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
  expect(screen.getByRole("button", { name: "批量补全" })).toBeEnabled();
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
