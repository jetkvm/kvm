import React, { useCallback, useEffect, useMemo, useState } from "react";
import clsx from "clsx";

import { Button } from "@/components/Button";
import InputField from "@/components/InputField";
import { JsonRpcResponse, useJsonRpc } from "@/hooks/useJsonRpc";
import notifications from "@/notifications";
import { m } from "@localizations/messages.js";

interface Hit {
  value: string;
  index: number;
}

function useCommandHistory(max = 300) {
  const { send } = useJsonRpc();
  const [items, setItems] = useState<string[]>([]);

  const deleteHistory = useCallback(() => {
    send("deleteSerialCommandHistory", {}, (resp: JsonRpcResponse) => {
      if ("error" in resp) {
        notifications.error(
          `Failed to delete serial command history: ${resp.error.data || "Unknown error"}`,
        );
      } else {
        setItems([]);
        notifications.success("Serial command history deleted");
      }
    });
  }, [send]);

  useEffect(() => {
    send("getSerialCommandHistory", {}, (resp: JsonRpcResponse) => {
      if ("error" in resp) {
        notifications.error(`Failed to get command history: ${resp.error.data || "Unknown error"}`);
      } else if ("result" in resp) {
        setItems(resp.result as string[]);
      }
    });
  }, [send]);

  const [pointer, setPointer] = useState<number>(-1); // -1 = fresh line
  const [anchorPrefix, setAnchorPrefix] = useState<string | null>(null);

  useEffect(() => {
    if (items.length > 1) {
      send("setSerialCommandHistory", { commandHistory: items }, (resp: JsonRpcResponse) => {
        if ("error" in resp) {
          notifications.error(
            `Failed to update command history: ${resp.error.data || "Unknown error"}`,
          );
          return;
        }
      });
    }
  }, [items, send]);

  const push = useCallback(
    (cmd: string) => {
      if (!cmd.trim()) return;
      setItems(prev => {
        const next = prev[prev.length - 1] === cmd ? prev : [...prev, cmd];
        return next.slice(-max);
      });
      setPointer(-1);
      setAnchorPrefix(null);
    },
    [max],
  );

  const resetTraversal = useCallback(() => {
    setPointer(-1);
    setAnchorPrefix(null);
  }, []);

  const up = useCallback(
    (draft: string) => {
      const pref = anchorPrefix ?? draft;
      if (anchorPrefix == null) setAnchorPrefix(pref);
      let i = pointer < 0 ? items.length - 1 : pointer - 1;
      for (; i >= 0; i--) {
        if (items[i].startsWith(pref)) {
          setPointer(i);
          return items[i];
        }
      }
      return draft;
    },
    [items, pointer, anchorPrefix],
  );

  const down = useCallback(
    (draft: string) => {
      const pref = anchorPrefix ?? draft;
      if (anchorPrefix == null) setAnchorPrefix(pref);
      let i = pointer < 0 ? 0 : pointer + 1;
      for (; i < items.length; i++) {
        if (items[i].startsWith(pref)) {
          setPointer(i);
          return items[i];
        }
      }
      setPointer(-1);
      return draft;
    },
    [items, pointer, anchorPrefix],
  );

  const search = useCallback(
    (query: string): Hit[] => {
      if (!query) return [];
      const q = query.toLowerCase();
      return [...items]
        .map((value, index) => ({ value, index }))
        .filter(x => x.value.toLowerCase().includes(q))
        .reverse(); // newest first
    },
    [items],
  );

  return { push, up, down, resetTraversal, search, deleteHistory };
}

function ReverseSearch({
  results,
  sel,
  setSel,
  onPick,
  onClose,
  onDeleteHistory,
}: {
  results: Hit[];
  sel: number;
  setSel: (i: number) => void;
  onPick: (val: string) => void;
  onClose: () => void;
  onDeleteHistory: () => void;
}) {
  const listRef = React.useRef<HTMLDivElement>(null);

  useEffect(() => {
    listRef.current
      ?.querySelector<HTMLDivElement>(`[data-idx="${sel}"]`)
      ?.scrollIntoView({ block: "nearest" });
  }, [sel, results]);

  return (
    <div
      className="absolute inset-x-3 bottom-full mb-2 rounded-xl bg-column p-1.5 ring-1 shadow-panel ring-line"
      role="listbox"
      aria-activedescendant={`rev-opt-${sel}`}
    >
      <div ref={listRef} className="max-h-48 overflow-auto">
        {results.length === 0 ? (
          <div className="px-2.5 py-1.5 text-[13px] text-ink-subtle">
            {m.serial_console_search_empty()}
          </div>
        ) : (
          results.map((r, i) => (
            <div
              id={`rev-opt-${i}`}
              data-idx={i}
              key={`${r.index}-${i}`}
              role="option"
              aria-selected={i === sel}
              className={clsx(
                "cursor-pointer truncate rounded-lg px-2.5 py-1.5 font-mono text-[13px] text-ink",
                i === sel && "bg-surface-strong",
              )}
              onMouseEnter={() => setSel(i)}
              onClick={() => onPick(r.value)}
            >
              {r.value}
            </div>
          ))
        )}
      </div>
      <div className="mt-1 flex items-center justify-between border-t border-line pt-1.5 pl-2.5 text-xs text-ink-subtle">
        <span>{m.serial_console_search_hint()}</span>
        <div className="flex items-center gap-x-1">
          <Button
            size="XS"
            theme="blank"
            text={m.serial_console_search_delete()}
            onClick={onDeleteHistory}
          />
          <Button size="XS" theme="blank" text={m.close()} onClick={onClose} />
        </div>
      </div>
    </div>
  );
}

const hint = "hidden text-xs whitespace-nowrap text-ink-faint select-none sm:block";

export function CommandInput({
  onSend,
  className,
  disabled,
}: {
  onSend: (line: string) => void;
  className?: string;
  disabled?: boolean;
}) {
  const [cmd, setCmd] = useState("");
  const [revOpen, setRevOpen] = useState(false);
  const [revQuery, setRevQuery] = useState("");
  const [sel, setSel] = useState(0);
  const { push, up, down, resetTraversal, search, deleteHistory } = useCommandHistory();

  const results = useMemo(() => search(revQuery), [revQuery, search]);

  const cmdInputRef = React.useRef<HTMLInputElement>(null);

  const closeSearch = (picked?: string) => {
    if (picked !== undefined) setCmd(picked);
    setRevOpen(false);
    requestAnimationFrame(() => cmdInputRef.current?.focus());
  };

  const handleKeyDown = (e: React.KeyboardEvent<HTMLInputElement>) => {
    const isMeta = e.ctrlKey || e.metaKey;

    if (e.key === "Enter" && !e.shiftKey && !isMeta) {
      e.preventDefault();
      if (!cmd) return;
      onSend(cmd);
      push(cmd);
      setCmd("");
      resetTraversal();
      return;
    }
    if (e.key === "ArrowUp") {
      e.preventDefault();
      setCmd(prev => up(prev));
      return;
    }
    if (e.key === "ArrowDown") {
      e.preventDefault();
      setCmd(prev => down(prev));
      return;
    }
    if (isMeta && e.key.toLowerCase() === "r") {
      e.preventDefault();
      setRevOpen(true);
      setRevQuery(cmd);
      setSel(0);
    }
  };

  return (
    <div className={clsx("relative", className)}>
      {revOpen ? (
        <>
          <InputField
            size="SM"
            autoFocus
            value={revQuery}
            onChange={e => {
              setRevQuery(e.target.value);
              setSel(0);
            }}
            onKeyDown={e => {
              if (e.key === "ArrowDown") {
                e.preventDefault();
                setSel(i => (i + 1) % Math.max(1, results.length));
              } else if (e.key === "ArrowUp") {
                e.preventDefault();
                setSel(i => (i - 1 + results.length) % Math.max(1, results.length));
              } else if (e.key === "Enter") {
                e.preventDefault();
                closeSearch(results[sel]?.value);
              } else if (e.key === "Escape") {
                e.preventDefault();
                e.stopPropagation();
                closeSearch();
              }
            }}
            placeholder={m.serial_console_search_placeholder()}
            aria-label={m.serial_console_search_placeholder()}
            className="font-mono"
          />
          <ReverseSearch
            results={results}
            sel={sel}
            setSel={setSel}
            onPick={closeSearch}
            onClose={() => closeSearch()}
            onDeleteHistory={deleteHistory}
          />
        </>
      ) : (
        <InputField
          ref={cmdInputRef}
          size="SM"
          disabled={disabled}
          value={cmd}
          onChange={e => {
            setCmd(e.target.value);
            resetTraversal();
          }}
          onKeyDown={handleKeyDown}
          placeholder={m.serial_console_input_placeholder()}
          aria-label={m.serial_console_input_placeholder()}
          className="font-mono"
          TrailingElm={<span className={hint}>{m.serial_console_input_hint()}</span>}
        />
      )}
    </div>
  );
}
