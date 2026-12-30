import { useState } from "react";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { vi } from "vitest";
import { BatchVerification } from "./batch-verification";
import { planVerificationBatches, verifyDrawBatch } from "@/lib/api/methods/lottery";

vi.mock("@/lib/api/methods/lottery", () => ({
  planVerificationBatches: vi.fn(),
  verifyDrawBatch: vi.fn(),
}));

test("停止后等待当前批次完成，刷新结果且不发送下一批", async () => {
  const user = userEvent.setup();
  const refresh = vi.fn().mockResolvedValue(undefined);
  const confirm = vi.spyOn(window, "confirm").mockReturnValue(true);
  vi.mocked(planVerificationBatches).mockResolvedValue([{ ids: ["one"] }, { ids: ["two"] }]);
  let finish: () => void = () => undefined;
  vi.mocked(verifyDrawBatch).mockImplementation(
    () =>
      new Promise((resolve) => {
        finish = () => resolve({ winningConflicts: 0, amountConflicts: 0, won: 0, notWon: 0, bonusPending: 0, supplemented: 0, matched: 0, mismatch: 0, partial: 0, unavailable: 1, applied: 0, corrected: 0, notApplied: 0, skipped: 0 });
      })
  );
  function Harness() {
    const [running, setRunning] = useState(false);
    return (
      <BatchVerification
        running={running}
        onRunningChange={setRunning}
        onRefresh={refresh}
        disabled={false}
        filters={{ lotteryCode: "", issue: "", drawDate: "", sort: "latest" }}
      />
    );
  }
  try {
    render(<Harness />);
    await user.click(screen.getByRole("button", { name: "批量核对" }));
    expect(verifyDrawBatch).toHaveBeenCalledWith(["one"]);
    await user.click(screen.getByRole("button", { name: "停止核对" }));
    finish();
    expect(await screen.findByText(/已停止 1 \/ 2 期.*不可用 1/)).toBeInTheDocument();
    expect(refresh).toHaveBeenCalledOnce();
    expect(confirm).not.toHaveBeenCalled();
    expect(verifyDrawBatch).toHaveBeenCalledTimes(1);
  } finally {
    confirm.mockRestore();
  }
});
