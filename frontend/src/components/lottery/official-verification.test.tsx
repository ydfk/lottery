import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { vi } from "vitest";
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

test("刷新失败时保留恢复入口并阻止采用失效公告", () => {
  const settlement = { ...official, changed: true };
  const stale = { ...ticket, settlement, official: { ...official, refreshFailed: true } };
  render(<VerificationDetails result={stale} onSettle={vi.fn()} />);
  expect(screen.getByRole("alert")).toHaveTextContent("本次查询失败");
  expect(screen.queryByRole("button", { name: "采用最新公告" })).not.toBeInTheDocument();
  expect(screen.getByRole("button", { name: "恢复接口结算" })).toBeEnabled();
});
