import { CircleAlert, Clock3, ShieldCheck } from "lucide-react";
import { useState, type ReactNode } from "react";
import { Button } from "@/components/ui/button";
import { NumberBalls } from "@/components/lottery/number-balls";
import { formatLotteryDateTime, getLotteryDisplayName } from "@/lib/lottery-display";
import { cn } from "@/lib/utils";
import type {
  DrawResult,
  OfficialVerification,
  SettleDraw,
  Ticket,
  VerificationStatus,
} from "@/types/lottery";

export const verificationLabels: Record<VerificationStatus, string> = {
  mismatch: "开奖有差异",
  matched: "开奖一致",
  partial: "奖级待补全",
  pending: "待核对",
  unavailable: "官方数据暂不可用",
};

export function VerificationBadge({ result }: { result: OfficialVerification }) {
  const status = result.verificationStatus ?? "pending";
  const differing = result.officialTicket?.different;
  const warning = differing || status === "mismatch";
  const Icon = warning ? CircleAlert : status === "matched" ? ShieldCheck : Clock3;
  return (
    <span
      className={cn(
        "inline-flex items-center gap-1 rounded-full px-2.5 py-1 text-xs font-medium",
        warning
          ? "bg-rose-50 text-rose-800"
          : status === "matched"
            ? "bg-emerald-50 text-emerald-800"
            : "bg-amber-50 text-amber-800"
      )}
    >
      <Icon className="size-3.5" aria-hidden />
      {differing ? "中奖结果有差异" : verificationLabels[status]}
      {result.settlement && (result.settlement.changed ? " · 公告已更新" : " · 已按官方结算")}
    </span>
  );
}

export function VerificationDetails({
  result,
  action,
  onSettle,
  disabled,
}: {
  result: Ticket | DrawResult;
  action?: ReactNode;
  onSettle?: SettleDraw;
  disabled?: boolean;
}) {
  const { official, officialTicket: ticket, settlement, issue, lotteryCode } = result;
  const [saving, setSaving] = useState(false);
  const drawId = "entries" in result ? result.drawId : result.id;
  const canonical = issue.length === 5 ? "20" + issue : issue;
  const supported = lotteryCode === "ssq" || (lotteryCode === "dlt" && canonical >= "2019019");
  const canAdopt =
    supported &&
    official &&
    !official.refreshFailed &&
    Object.keys(official.prizes).length > 0 &&
    (!settlement || settlement.changed);

  async function changeSource(source: "official" | "jisuapi") {
    if (!onSettle || !drawId || saving) return;
    const label = source === "official" ? "采用官方结果" : "恢复接口结算";
    if (
      !window.confirm(
        `${getLotteryDisplayName(lotteryCode)}第 ${issue} 期确定${label}？将重算此账号本期全部票据和推荐，并更新中奖统计。可随时切换结算来源。`
      )
    )
      return;
    setSaving(true);
    try {
      await onSettle(drawId, {
        source,
        checkedAt: source === "official" ? official?.checkedAt : undefined,
        ticketId: "entries" in result ? result.id : undefined,
      });
    } finally {
      setSaving(false);
    }
  }

  const warning = ticket?.different || result.verificationStatus === "mismatch";
  return (
    <section
      className={cn(
        "space-y-3 rounded-2xl border p-4 text-sm",
        warning ? "border-rose-200" : "border-slate-200"
      )}
    >
      <div className="flex flex-wrap items-center justify-between gap-2">
        <VerificationBadge result={result} />
        {action}
      </div>
      {result.verificationMessage && (
        <p role="alert" className="text-amber-800">{result.verificationMessage}</p>
      )}
      {official && (
        <>
          {official.refreshFailed && (
            <p role="alert" className="text-amber-800">
              本次查询失败，仍显示上次核对结果。
            </p>
          )}
          {ticket && (
            <p className="font-semibold">
              按官方数据复算 ·{" "}
              {ticket.isWinning
                ? ticket.prizeNames.join("、") +
                  " · " +
                  (ticket.prizeAmount == null ? "奖金待确认" : "¥ " + ticket.prizeAmount.toFixed(2))
                : "未中奖"}
            </p>
          )}
          <p className="text-xs text-slate-600">
            {official.source} · {formatLotteryDateTime(official.checkedAt)} 核对
          </p>
          <NumberBalls
            redNumbers={official.redNumbers}
            blueNumbers={official.blueNumbers}
            compact
          />
          {official.differences.map((message) => (
            <p key={message} className={warning ? "text-rose-800" : "text-amber-800"}>
              {message}
            </p>
          ))}
          {Object.keys(official.prizes).length > 0 && (
            <details>
              <summary className="cursor-pointer text-slate-700">官方单注奖金与注数</summary>
              {Object.entries(official.prizes).map(([name, prize]) => (
                <div key={name} className="mt-2 flex flex-wrap justify-between gap-1 tabular-nums">
                  <span>{name}</span>
                  <span>
                    ¥ {prize.singleBonus.toLocaleString("zh-CN")} ·{" "}
                    {prize.winnerCount.toLocaleString("zh-CN")} 注
                  </span>
                </div>
              ))}
            </details>
          )}
        </>
      )}
      {settlement && (
        <div className="space-y-2 text-sm text-slate-700">
          <p>当前按官方结算 · {formatLotteryDateTime(settlement.checkedAt)}</p>
          {settlement.changed && (
            <>
              <p className="text-amber-800">最新公告与已采用的结果不同，当前仍按以下号码结算。</p>
              <NumberBalls
                redNumbers={settlement.redNumbers}
                blueNumbers={settlement.blueNumbers}
                compact
              />
            </>
          )}
        </div>
      )}
      {onSettle && drawId && (canAdopt || settlement) && (
        <div className="flex flex-wrap items-center gap-2">
          {canAdopt && (
            <Button
              type="button"
              disabled={saving || disabled}
              onClick={() => void changeSource("official")}
            >
              {settlement ? "采用最新公告" : "以官方为准"}
            </Button>
          )}
          {settlement && (
            <Button
              type="button"
              variant="outline"
              disabled={saving || disabled}
              onClick={() => void changeSource("jisuapi")}
            >
              恢复接口结算
            </Button>
          )}
          {saving && <span role="status">正在重算本期奖金…</span>}
        </div>
      )}
      <p className="text-xs text-slate-500">活动派奖未计入官方结算，兑奖请以官方公告为准。</p>
    </section>
  );
}
