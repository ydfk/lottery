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
  partial: "号码一致 · 奖级不全",
  pending: "待核对",
  unavailable: "官方数据暂不可用",
};

function prizeRank(name: string) {
  const index = "一二三四五六七八九".indexOf(name[0]);
  return index < 0 ? 9 : index;
}

export function confirmOfficialResult(result: DrawResult | Ticket) {
  const { official, lotteryCode, issue } = result;
  if (!official || official.refreshFailed || !Object.keys(official.prizes).length) return false;
  const heading = getLotteryDisplayName(lotteryCode) + "第 " + issue + " 期";
  const correction = official.correctedIssue
    ? `${official.correctionDate} 官方为第 ${official.correctedIssue} 期。确认更正对应票据和推荐的期号，并按官方公告重算奖金和统计？`
    : "是否采用官方结果，重算此账号本期全部票据和推荐，并更新中奖统计？";
  const trial = officialTrial(result);
  const amount = trial?.different
    ? [trial.isWinning ? `按官方复算，中奖金额 ${trial.prizeAmount == null ? "待公布" : "¥" + trial.prizeAmount.toFixed(2)}` : "按官方复算，未中奖"]
    : [];
  return window.confirm([heading, ...amount, ...official.differences.slice(0, 3), correction].join("\n"));
}

type VerificationResult = OfficialVerification & Pick<DrawResult, "myResult">;

export function officialTrial(result: VerificationResult) {
  if (result.official?.refreshFailed || result.official?.correctedIssue) return;
  return result.officialTicket ?? result.myResult?.official;
}

export function hasOutcomeConflict(result: VerificationResult) {
  const trial = officialTrial(result);
  if (trial?.different || result.official?.correctedIssue) return true;
  if (result.official?.prizeOnlyDifference && trial && !trial.isWinning) return false;
  return result.verificationStatus === "mismatch";
}

export function verificationText(result: VerificationResult, compact = false) {
  const { official, settlement, verificationStatus: status = "pending" } = result;
  if (official?.refreshFailed) return "核对失败，请重试";
  if (official?.correctedIssue) return "期号有差异";
  const trial = officialTrial(result);
  if (trial) {
    const amount = trial.prizeAmount == null ? "奖金待确认" : "¥ " + trial.prizeAmount.toFixed(2);
    const outcome = trial.isWinning ? "官方中奖 · " + amount : "官方未中奖";
    if (trial.different) return outcome + " · 有差异";
    if (settlement?.changed) return outcome + " · 公告已更新";
    if (trial.isWinning && trial.prizeAmount == null) return outcome;
    if (hasOutcomeConflict(result) && !settlement) return outcome + " · 开奖有差异";
    if (compact) return settlement ? "已按官方结算" : "官方已核实";
    return outcome + (settlement ? " · 已结算" : " · 结果一致");
  }
  if (settlement?.changed) return "公告已更新";
  if (settlement) return "已按官方结算";
  if (status === "partial") return "号码一致";
  if (status === "matched" && official?.supplementedPrizes?.length) return "官方已补全";
  return verificationLabels[status];
}

export function VerificationBadge({ result }: { result: VerificationResult }) {
  const status = result.verificationStatus ?? "pending";
  const trial = officialTrial(result);
  const warning = trial?.different || result.settlement?.changed || !!result.official?.correctedIssue ||
    (hasOutcomeConflict(result) && !result.settlement);
  const verified = !result.official?.refreshFailed && !(trial?.isWinning && trial.prizeAmount == null) &&
    (trial || result.settlement || status === "matched" || status === "partial");
  const Icon = warning ? CircleAlert : verified ? ShieldCheck : Clock3;
  return (
    <span
      title={verificationText(result)}
      className={cn(
        "inline-flex items-center gap-1 rounded-full px-2.5 py-1 text-xs font-medium",
        warning ? "bg-rose-50 text-rose-800" : verified ? "bg-emerald-50 text-emerald-800" : "bg-amber-50 text-amber-800"
      )}
    >
      <Icon className="size-3.5" aria-hidden />
      {verificationText(result, true)}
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
  const { official, settlement, issue, lotteryCode } = result;
  const ticket = officialTrial(result);
  const [saving, setSaving] = useState(false);
  const drawId = "entries" in result ? result.drawId : result.id;
  const canonical = issue.length === 5 ? "20" + issue : issue;
  const supported = lotteryCode === "ssq" || (lotteryCode === "dlt" && canonical >= "2019019");
  const canAdopt =
    supported &&
    official &&
    !official.refreshFailed &&
    Object.keys(official.prizes).length > 0 &&
    (!settlement || settlement.changed || !!official.correctedIssue);

  async function changeSource(source: "official" | "jisuapi") {
    if (!onSettle || !drawId || saving) return;
    if (source === "official" ? !confirmOfficialResult(result) :
      !window.confirm(`${getLotteryDisplayName(lotteryCode)}第 ${issue} 期确定恢复接口结算并重算奖金和统计？`)) return;
    setSaving(true);
    try {
      await onSettle(drawId, {
        source,
        correctedIssue: source === "official" ? official?.correctedIssue : undefined,
        checkedAt: source === "official" ? official?.checkedAt : undefined,
        ticketId: "entries" in result ? result.id : undefined,
      });
    } finally {
      setSaving(false);
    }
  }

  const warning = ticket?.different || (hasOutcomeConflict(result) && !settlement);
  const prizeOnly = result.verificationStatus === "partial" || official?.prizeOnlyDifference;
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
          {!prizeOnly && official.differences.map((message) => (
            <p key={message} className="text-rose-800">{message}</p>
          ))}
          {(Object.keys(official.prizes).length > 0 || prizeOnly) && (
            <details>
              <summary className="cursor-pointer text-slate-700">官方单注奖金与注数</summary>
              {!!official.supplementedPrizes?.length && !official.refreshFailed && (
                <p className="text-sm text-emerald-800">已用官方公告补全{official.supplementedPrizes.join("、")}。</p>
              )}
              {prizeOnly && official.differences.map((message) => (
                <p key={message} className="text-amber-800">{message}</p>
              ))}
              {Object.entries(official.prizes).sort(([a], [b]) => prizeRank(a) - prizeRank(b)).map(([name, prize]) => (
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
