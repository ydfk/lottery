import { useState } from "react";

// 同一期多张票共享开奖 ID，勾选其中一张即核对该期全部票据。
export function useBatchSelection(ids: string[], scope: string) {
  const [selection, setSelection] = useState({ scope, ids: new Set<string>() });
  const visible = new Set(ids.filter(Boolean));
  const selected = selection.scope === scope ? selection.ids : new Set<string>();
  const all = visible.size > 0 && [...visible].every((id) => selected.has(id));

  function toggle(keys: Set<string>, checked: boolean) {
    const next = new Set(selected);
    for (const id of keys) {
      if (checked) next.add(id);
      else next.delete(id);
    }
    setSelection({ scope, ids: next });
  }

  return {
    selected,
    clear: () => setSelection({ scope, ids: new Set() }),
    checkbox(label: string, disabled: boolean, id?: string) {
      return (
        <input
          type="checkbox"
          className="size-4 cursor-pointer align-middle accent-sky-900 disabled:cursor-default"
          aria-label={label}
          disabled={disabled || !visible.size || id === ""}
          checked={id === undefined ? all : selected.has(id)}
          ref={(node) => {
            if (node && id === undefined) node.indeterminate = !all && [...visible].some((key) => selected.has(key));
          }}
          onClick={(event) => event.stopPropagation()}
          onChange={(event) => toggle(id === undefined ? visible : new Set([id]), event.target.checked)}
        />
      );
    },
  };
}

export type BatchSelection = ReturnType<typeof useBatchSelection>;
