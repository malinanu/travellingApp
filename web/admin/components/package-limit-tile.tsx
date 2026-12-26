'use client';

// One editable allowance on a package card (a number, or unlimited = -1),
// matching the Offers / Flash / Seats tiles in the package builder.

export default function PackageLimitTile({
  label,
  value,
  fallback,
  onChange,
}: {
  label: string;
  /** -1 = unlimited. Undefined only for a catalogue saved before this limit existed. */
  value: number | undefined;
  /** Number set when switching from unlimited back to a limit. */
  fallback: number;
  onChange: (v: number) => void;
}) {
  const v = value ?? fallback;
  return (
    <div className="p-1.5 rounded bg-black/5 dark:bg-white/5">
      <span className="text-[9px] font-bold uppercase tracking-wider text-muted block">{label}</span>
      <div className="mt-1 flex items-center justify-center gap-1">
        {v === -1 ? (
          <button
            type="button"
            onClick={() => onChange(fallback)}
            className="text-[11px] font-bold text-accent bg-accent/10 px-1.5 py-0.5 rounded"
            title="Click to set numerical limit"
          >
            Unlimited
          </button>
        ) : (
          <div className="flex items-center gap-0.5">
            <input
              type="number"
              min="0"
              value={v}
              onChange={(e) => onChange(Math.max(0, parseInt(e.target.value, 10) || 0))}
              className="w-8 text-center text-[11px] font-bold bg-transparent outline-none border-b border-line"
            />
            <button
              type="button"
              onClick={() => onChange(-1)}
              className="text-[10px] text-muted hover:text-accent font-bold"
              title="Set unlimited"
            >
              ∞
            </button>
          </div>
        )}
      </div>
    </div>
  );
}
