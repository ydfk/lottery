import { useEffect, useRef, useState } from "react";
import { ListChecks } from "lucide-react";
import { Button } from "@/components/ui/button";
import { planVerificationBatches, verifyDrawBatch } from "@/lib/api/methods/lottery";
import type { DrawResultFilters, VerificationCounts } from "@/types/lottery";

interface BatchVerificationProps {
  filters: DrawResultFilters;
  scopeLabel?: string;
  disabled: boolean;
  running: boolean;
  onRunningChange: (running: boolean) => void;
  onRefresh: () => Promise<void>;
}

function summary(counts: VerificationCounts) {
  return `一致 ${counts.matched} · 差异 ${counts.mismatch} · 已补全 ${counts.supplemented} · 待补全 ${counts.partial} · 不可用 ${counts.unavailable} · 已应用 ${counts.applied}（更正期号 ${counts.corrected}） · 未应用 ${counts.notApplied} · 跳过 ${counts.skipped}`;
}

export function BatchVerification(props: BatchVerificationProps) {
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
    props.onRunningChange(true);
    setMessage("正在统计需要核对的期数…");
    const counts: VerificationCounts = {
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
      const batches = await planVerificationBatches(props.filters);
      if (stopped.current) {
        setMessage("已取消");
        return;
      }
      const total = batches.reduce((sum, batch) => sum + batch.ids.length, 0);
      if (!total) {
        setMessage("当前筛选范围内没有需要补查的记录。");
        return;
      }
      started = true;
      for (const batch of batches) {
        if (stopped.current) break;
        setMessage(`核对中 ${completed} / ${total} 期 · ${summary(counts)}`);
        const result = await verifyDrawBatch(batch.ids);
        for (const key of Object.keys(counts) as (keyof VerificationCounts)[]) {
          counts[key] += result[key] ?? 0;
        }
        completed += batch.ids.length;
        if (stopped.current || completed === total) break;
        setMessage(`核对中 ${completed} / ${total} 期 · ${summary(counts)}`);
        await new Promise((resolve) => setTimeout(resolve, 2000));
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
    <div className="flex flex-wrap items-center gap-3 rounded-2xl border border-slate-200 bg-white p-3">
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
        <Button type="button" className="shrink-0 rounded-full" disabled={props.disabled} onClick={() => void start()}>
          <ListChecks aria-hidden /> 批量补全
        </Button>
      )}
      <div className="min-w-48 flex-1 text-sm text-slate-600" role="status">
        {message || `${props.scopeLabel ?? "当前筛选范围"}。自动按官方公告补全奖级、更正期号并重算本账号奖金。`}
      </div>
    </div>
  );
}
