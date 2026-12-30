import { useEffect, useRef, useState } from "react";
import { ListChecks } from "lucide-react";
import { getLotteryDisplayName } from "@/lib/lottery-display";
import { comparisonText } from "./official-verification";
import type { BatchSelection } from "./batch-selection";
import { Button } from "@/components/ui/button";
import { planVerificationBatches, verifyDrawBatch } from "@/lib/api/methods/lottery";
import type { DrawResultFilters, VerificationBatchResult, VerificationCounts } from "@/types/lottery";

interface BatchVerificationProps {
  filters: DrawResultFilters;
  scopeLabel?: string;
  selection?: BatchSelection;
  disabled: boolean;
  running: boolean;
  onRunningChange: (running: boolean) => void;
  onRefresh: () => Promise<void>;
}

function summary(counts: VerificationCounts) {
  return [
    `中奖与否不一致 ${counts.winningConflicts} 期`, `金额不一致 ${counts.amountConflicts} 期`,
    `官方已中奖 ${counts.won} 期`, `未中奖 ${counts.notWon} 期`,
    counts.bonusPending && `中奖金额待确认 ${counts.bonusPending} 期`,
    counts.mismatch && `开奖差异 ${counts.mismatch} 期`,
    counts.corrected && `更正期号 ${counts.corrected} 期`,
    counts.unavailable && `官方不可用 ${counts.unavailable} 期`,
    counts.notApplied && `未应用 ${counts.notApplied} 期`,
    counts.skipped && `跳过 ${counts.skipped} 期，请重新核对`,
  ].filter(Boolean).join(" · ");
}

export function BatchVerification(props: BatchVerificationProps) {
  const selected = props.selection?.selected;
  const [conflicts, setConflicts] = useState<NonNullable<VerificationBatchResult["conflicts"]>>([]);
  const [message, setMessage] = useState("");
  const [stopping, setStopping] = useState(false);
  const stopped = useRef(false);
  const mounted = useRef(false);

  useEffect(() => {
    mounted.current = true;
    return () => {
      stopped.current = true;
      mounted.current = false;
    };
  }, []);

  async function start() {
    if (props.running) return;
    stopped.current = false;
    setStopping(false);
    setConflicts([]);
    props.onRunningChange(true);
    setMessage("正在统计需要核对的期数…");
    const counts: VerificationCounts = {
      winningConflicts: 0,
      amountConflicts: 0,
      won: 0,
      notWon: 0,
      bonusPending: 0,
      supplemented: 0,
      matched: 0,
      mismatch: 0,
      partial: 0,
      unavailable: 0,
      applied: 0,
      corrected: 0,
      notApplied: 0,
      skipped: 0,
    };
    let completed = 0;
    let started = false;
    try {
      const plan = await planVerificationBatches(props.filters);
      const batches = selected?.size
        ? plan.map(({ ids }) => ({ ids: ids.filter((id) => selected.has(id)) })).filter(({ ids }) => ids.length)
        : plan;
      if (stopped.current) {
        setMessage("已取消");
        return;
      }
      const total = batches.reduce((sum, batch) => sum + batch.ids.length, 0);
      if (!total) {
        setMessage("当前范围内没有可核对的开奖记录，请刷新后重试。");
        return;
      }
      started = true;
      for (const batch of batches) {
        if (stopped.current) break;
        setMessage(`核对中 ${completed} / ${total} 期 · ${summary(counts)}`);
        const result = await verifyDrawBatch(batch.ids);
        const found = result.conflicts;
        if (found?.length) setConflicts((current) => [...current, ...found]);
        for (const key of Object.keys(counts) as (keyof VerificationCounts)[]) {
          counts[key] += result[key] ?? 0;
        }
        completed += batch.ids.length;
        if (stopped.current || completed === total) break;
        setMessage(`核对中 ${completed} / ${total} 期 · ${summary(counts)}`);
        await new Promise((resolve) => setTimeout(resolve, 2000));
      }
      if (completed === total && counts.skipped === 0 && counts.unavailable === 0 && counts.notApplied === 0) {
        props.selection?.clear();
      }
      setMessage(
        `${completed === total ? "已完成" : "已停止"} ${completed} / ${total} 期 · ${summary(counts)}`
      );
    } catch (error) {
      const reason = error instanceof Error ? error.message : "请稍后重试";
      setMessage(`核对中断，已完成 ${completed} 期。${reason}`);
    } finally {
      if (mounted.current) {
        props.onRunningChange(false);
        if (started) await props.onRefresh();
      }
    }
  }

  return (
    <div className="flex min-w-0 flex-1 flex-wrap items-center justify-end gap-2">
      {props.running ? (
        <Button
          type="button"
          variant="outline"
          disabled={stopping}
          onClick={() => {
            stopped.current = true;
            setStopping(true);
          }}
        >
          {stopping ? "正在停止…" : "停止核对"}
        </Button>
      ) : (
        <Button type="button" className="h-10 shrink-0 rounded-full px-4" disabled={props.disabled} onClick={() => void start()}>
          <ListChecks aria-hidden /> 批量核对
        </Button>
      )}
      {!!selected?.size && !props.running && (
        <button className="text-xs text-sky-900 underline" type="button" onClick={props.selection?.clear}>
          清空选择
        </button>
      )}
      <div className="order-first min-w-40 max-w-lg text-xs leading-5 text-slate-600" role="status">
        {message || (selected?.size ? `已选 ${selected.size} 期` : props.scopeLabel)}
        {!!conflicts.length && (
          <ul className="mt-1 max-h-32 space-y-1 overflow-y-auto font-semibold text-rose-800">
            {conflicts.map(({ lotteryCode, issue, trial }, index) => (
              <li key={`${lotteryCode}-${issue}-${index}`}>
                {getLotteryDisplayName(lotteryCode)} {issue} · {comparisonText(trial)}
              </li>
            ))}
          </ul>
        )}
        {!props.running && (
          <p>{selected?.size ? `仅核对选中的 ${selected.size} 期` : "未勾选时核对全部筛选结果"}，自动按官方重算，保留极速与官方对比。</p>
        )}
      </div>
    </div>
  );
}
