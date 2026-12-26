interface SoftHintProps {
  /* The quiet line itself; empty leaves the slot silent (and, with a
     min-height on the slot, keeps its height so nothing below moves). */
  text: string
  className?: string
  /* Static line the slot falls back to while there is no hint (the strategy
     list's restart hint). Rendered outside the live region, so clearing a
     hint never re-announces it. */
  fallback?: string
}

/**
 * Quiet status line for answers that are not failures — today the helper
 * saying BUSY while a strategy probe owns the engine. Muted ink, no icon, no
 * close button, no error code: information, not an alarm. The live region is
 * a persistent span (role="status", polite), so a repeated action only swaps
 * the words in place — no second region, no alert tone — and clearing it is
 * silent.
 */
export default function SoftHint({ text, className, fallback }: SoftHintProps) {
  return (
    <p className={className ? `soft-hint ${className}` : 'soft-hint'}>
      <span className="soft-hint-text" role="status" aria-live="polite" aria-atomic="true">
        {text}
      </span>
      {!text && fallback ? <span className="soft-hint-fallback">{fallback}</span> : null}
    </p>
  )
}
