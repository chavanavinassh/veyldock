import { useEffect, useId, useMemo, useRef, useState } from 'react'
import { X } from 'lucide-react'
import { extractBareAddress, isValidEmailAddress, parseEmailAddressTokens } from '@/lib/compose'
import { cn } from '@/lib/utils'
import type { ContactSuggestion } from '@/types'

interface Props {
  label: string
  values: string[]
  onChange: (next: string[]) => void
  contacts: ContactSuggestion[]
  onQueryChange?: (q: string) => void
  onDraftInputChange?: (val: string) => void
  placeholder?: string
  required?: boolean
  inputRef?: React.RefObject<HTMLInputElement>
  rightSlot?: React.ReactNode
  autoFocus?: boolean
}

export function RecipientField({
  label,
  values,
  onChange,
  contacts,
  onQueryChange,
  onDraftInputChange,
  placeholder = 'recipient@example.com',
  required = false,
  inputRef,
  rightSlot,
  autoFocus = false,
}: Props) {
  const inputId = useId()
  const listboxId = useId()
  const errorId = useId()
  const internalRef = useRef<HTMLInputElement>(null)
  const resolvedRef = inputRef ?? internalRef
  const containerRef = useRef<HTMLDivElement>(null)

  const [draftInput, setDraftInput] = useState('')
  const [dropdownOpen, setDropdownOpen] = useState(false)
  const [highlightIdx, setHighlightIdx] = useState(0)
  const [validationError, setValidationError] = useState('')

  const selectedSet = useMemo(
    () => new Set(values.map(v => extractBareAddress(v))),
    [values],
  )

  const filteredSuggestions = useMemo(() => {
    const q = draftInput.trim().toLowerCase()
    const available = contacts.filter(c => !selectedSet.has(c.email.toLowerCase()))
    if (!q) return available.slice(0, 6)
    return available
      .filter(c =>
        c.email.toLowerCase().includes(q) ||
        (c.name ?? '').toLowerCase().includes(q),
      )
      .slice(0, 8)
  }, [contacts, draftInput, selectedSet])

  useEffect(() => {
    setHighlightIdx(0)
  }, [draftInput, filteredSuggestions.length])

  useEffect(() => {
    const onDocDown = (e: MouseEvent) => {
      if (containerRef.current && !containerRef.current.contains(e.target as Node)) {
        setDropdownOpen(false)
      }
    }
    document.addEventListener('mousedown', onDocDown)
    return () => document.removeEventListener('mousedown', onDocDown)
  }, [])

  const addEmails = (addrs: string[]) => {
    const next = [...values]
    const seen = new Set(next.map(v => extractBareAddress(v)))
    for (const raw of addrs) {
      const bare = extractBareAddress(raw)
      if (bare && isValidEmailAddress(bare) && !seen.has(bare)) {
        seen.add(bare)
        next.push(bare)
      }
    }
    if (next.length !== values.length) {
      onChange(next)
    }
  }

  const commitDraftText = (clearErrorOnly = false): boolean => {
    const raw = draftInput.trim()
    if (!raw) {
      setValidationError('')
      return true
    }
    const parsed = parseEmailAddressTokens(raw)
    if (parsed.length > 0) {
      addEmails(parsed)
      setDraftInput('')
      onDraftInputChange?.('')
      onQueryChange?.('')
      setValidationError('')
      return true
    }
    if (!clearErrorOnly) {
      setValidationError('Enter a valid email address (e.g. name@domain.com).')
    }
    return false
  }

  const handleSelectSuggestion = (contact: ContactSuggestion) => {
    addEmails([contact.email])
    setDraftInput('')
    onDraftInputChange?.('')
    onQueryChange?.('')
    setValidationError('')
    setDropdownOpen(false)
    resolvedRef.current?.focus()
  }

  const handleKeyDown = (e: React.KeyboardEvent<HTMLInputElement>) => {
    if (e.nativeEvent.isComposing) return

    if (dropdownOpen && filteredSuggestions.length > 0) {
      if (e.key === 'ArrowDown') {
        e.preventDefault()
        setHighlightIdx(i => (i + 1) % filteredSuggestions.length)
        return
      }
      if (e.key === 'ArrowUp') {
        e.preventDefault()
        setHighlightIdx(i => (i - 1 + filteredSuggestions.length) % filteredSuggestions.length)
        return
      }
      if (e.key === 'Enter' && draftInput.trim() && !isValidEmailAddress(draftInput.trim())) {
        e.preventDefault()
        const picked = filteredSuggestions[highlightIdx]
        if (picked) handleSelectSuggestion(picked)
        return
      }
      if (e.key === 'Escape') {
        e.preventDefault()
        setDropdownOpen(false)
        return
      }
    }

    if (e.key === 'Enter' || e.key === ',' || e.key === ';') {
      if (draftInput.trim()) {
        e.preventDefault()
        commitDraftText(false)
      } else if (e.key !== 'Enter') {
        e.preventDefault()
      }
      return
    }

    if (e.key === 'Backspace' && !draftInput && values.length > 0) {
      onChange(values.slice(0, -1))
    }
  }

  const activeDescendant =
    dropdownOpen && filteredSuggestions[highlightIdx]
      ? `${listboxId}-opt-${highlightIdx}`
      : undefined

  return (
    <div ref={containerRef} className="relative">
      <div className="flex items-center justify-between gap-2 mb-1">
        <label htmlFor={inputId} className="block text-[11px] font-medium text-secondary">
          {label}
          {required && <span aria-hidden="true" className="text-emerald-400 ml-0.5">*</span>}
        </label>
        {rightSlot}
      </div>

      <div
        onClick={() => resolvedRef.current?.focus()}
        className={cn(
          'min-h-[36px] flex flex-wrap items-center gap-1.5 px-2.5 py-1 rounded-lg border bg-surface-0 transition-colors cursor-text',
          validationError
            ? 'border-red-500/70'
            : 'border-border focus-within:border-emerald-500/50',
        )}
      >
        {values.map(addr => (
          <span
            key={addr}
            className="inline-flex items-center gap-1 max-w-full px-2 py-0.5 rounded-md bg-emerald-500/12 border border-emerald-500/25 text-[11px] font-mono text-primary"
          >
            <span className="truncate">{addr}</span>
            <button
              type="button"
              onClick={e => {
                e.stopPropagation()
                onChange(values.filter(v => v !== addr))
              }}
              aria-label={`Remove ${addr}`}
              className="text-muted hover:text-primary shrink-0 rounded"
            >
              <X className="size-3" />
            </button>
          </span>
        ))}

        <input
          ref={resolvedRef}
          id={inputId}
          type="text"
          inputMode="email"
          autoComplete="email"
          autoCorrect="off"
          autoCapitalize="none"
          spellCheck={false}
          autoFocus={autoFocus}
          role="combobox"
          aria-autocomplete="list"
          aria-expanded={dropdownOpen && filteredSuggestions.length > 0}
          aria-controls={listboxId}
          aria-activedescendant={activeDescendant}
          aria-invalid={validationError ? 'true' : undefined}
          aria-describedby={validationError ? errorId : undefined}
          value={draftInput}
          placeholder={values.length === 0 ? placeholder : 'Add another…'}
          onFocus={() => setDropdownOpen(true)}
          onBlur={() => {
            // Defer blur commit slightly so suggestion clicks complete cleanly
            setTimeout(() => {
              if (!containerRef.current?.contains(document.activeElement)) {
                commitDraftText(false)
                setDropdownOpen(false)
              }
            }, 120)
          }}
          onChange={e => {
            const val = e.target.value
            setValidationError('')
            if (val.includes(',') || val.includes(';')) {
              const parts = val.split(/[,;]+/)
              const trailing = parts.pop() ?? ''
              const committed = parseEmailAddressTokens(parts.join(','))
              if (committed.length > 0) addEmails(committed)
              setDraftInput(trailing)
              onDraftInputChange?.(trailing)
              onQueryChange?.(trailing)
            } else {
              setDraftInput(val)
              onDraftInputChange?.(val)
              onQueryChange?.(val)
            }
            setDropdownOpen(true)
          }}
          onKeyDown={handleKeyDown}
          className="flex-1 min-w-[140px] bg-transparent text-xs text-primary placeholder-muted outline-none py-0.5"
        />
      </div>

      {validationError && (
        <p id={errorId} role="alert" className="text-[11px] text-red-400 mt-1">
          {validationError}
        </p>
      )}

      {dropdownOpen && filteredSuggestions.length > 0 && (
        <ul
          id={listboxId}
          role="listbox"
          aria-label={`Suggested ${label} contacts`}
          className="absolute left-0 right-0 top-full mt-1 z-30 max-h-48 overflow-y-auto scroll-pane rounded-xl border border-border bg-surface-1 shadow-xl py-1"
        >
          {filteredSuggestions.map((c, idx) => (
            <li
              key={c.email}
              id={`${listboxId}-opt-${idx}`}
              role="option"
              aria-selected={idx === highlightIdx}
              onMouseDown={e => {
                e.preventDefault()
                handleSelectSuggestion(c)
              }}
              className={cn(
                'px-3 py-1.5 text-xs flex items-center justify-between gap-2 cursor-pointer transition-colors',
                idx === highlightIdx ? 'bg-emerald-500/15 text-primary' : 'text-secondary hover:bg-surface-2',
              )}
            >
              <span className="truncate font-medium">
                {c.name ? `${c.name} ` : ''}
                <span className="font-mono text-[11px] text-muted">
                  {c.name ? `<${c.email}>` : c.email}
                </span>
              </span>
            </li>
          ))}
        </ul>
      )}
    </div>
  )
}
