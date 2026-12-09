interface ErrorNoticeProps {
  message: string
  code?: string
  action?: { label: string; onClick: () => void }
}

/**
 * Error notice: one human phrase (at most two lines), the fixed support code
 * as a small mono chip inside the same paragraph, and one text action on the
 * right. Compact on purpose — an error is a line of text, not a screen.
 * Technical detail never reaches this component: it goes to the log instead.
 */
export default function ErrorNotice({ message, code, action }: ErrorNoticeProps) {
  const copyCode = () => {
    if (!code || !navigator.clipboard) return
    void navigator.clipboard.writeText(code).catch(() => undefined)
  }

  return (
    <div className="notice" role="alert">
      <p className="notice-text">
        {message}
        {code ? (
          <>
            {' '}
            <button
              type="button"
              className="notice-code"
              onClick={copyCode}
              title="Скопировать код"
            >
              {code}
            </button>
          </>
        ) : null}
      </p>
      {action ? (
        <button type="button" className="notice-action" onClick={action.onClick}>
          {action.label}
        </button>
      ) : null}
    </div>
  )
}
