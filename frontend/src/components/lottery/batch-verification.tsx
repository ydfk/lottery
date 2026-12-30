import { useEffect, useRef, useState } from "react";
import { ListChecks } from "lucide-react";
import { Button } from "@/components/ui/button";
import { planVerificationBatches, verifyDrawBatch } from "@/lib/api/methods/lottery";
import type { DrawResultFilters, VerificationCounts } from "@/types/lottery";

interface BatchVerificationProps {
  filters: DrawResultFilters;
  disabled: boolean;
  running: boolean;
  onRunningChange: (running: boolean) => void;
  onRefresh: () => Promise<void>;
}

function summary(counts: VerificationCounts) {
  return `一致 ${counts.matched} · 差异 ${counts.mismatch} · 待补全 ${counts.partial} · 不可用 ${counts.unavailable} · 跳过 ${counts.skipped}`;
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
      matched: 0,
      mismatch: 0,
      partial: 0,
      unavailable: 0,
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
      if (
        !window.confirm(
          `核对当前筛选范围内全部 ${total} 期？共 ${batches.length} 批，包含尚未加载的记录。不会修改结算来源或奖金。离开开奖页将停止后续批次。`
        )
      ) {
        setMessage("");
        return;
      }
      started = true;
      for (const batch of batches) {
        if (stopped.current) break;
        setMessage(`核对中 ${completed} / ${total} 期 · ${summary(counts)}`);
        const result = await verifyDrawBatch(batch.ids);
        for (const key of Object.keys(counts) as (keyof VerificationCounts)[]) {
          counts[key] += result[key];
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
        if (started) await props.onRefresh();
        props.onRunningChange(false);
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
        <Button type="button" disabled={props.disabled} onClick={() => void start()}>
          <ListChecks aria-hidden /> 批量核对
        </Button>
      )}
      <div className="text-sm text-slate-600" role="status">
        {message ||
          "按当前筛选核对全部历史记录，仅处理待核对、官方数据暂不可用和奖级待补全的期次。"}
      </div>
    </div>
  );
}
