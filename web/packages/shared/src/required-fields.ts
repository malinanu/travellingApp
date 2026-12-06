import { createElement, useCallback, useState, type ReactElement } from 'react';

/**
 * "Validate before submit" for every portal form.
 *
 * Submit buttons stay clickable (disabled only while a request is in
 * flight). On click the form calls `check(rules)` first: each rule is the
 * field's error message, or null when the field is fine. Anything non-null
 * is stored in `errors`, the first bad field (in page order) is scrolled to
 * and focused, and `check` returns false so the form sends nothing.
 *
 * Mark each field with `{...fieldProps('email')}` — that adds
 * `data-field` (what `check` scrolls to), `aria-invalid` (what the red glow
 * CSS keys off) and `aria-describedby` pointing at the message rendered by
 * `<FieldError id={fieldErrorId('email')} message={errors.email} />`.
 *
 * As soon as a field becomes valid again, call `clear(key)` from its
 * onChange so its glow goes away without waiting for the next submit.
 * Optional fields simply never get a rule.
 */

export type FieldRules = Record<string, string | null>;

export interface FieldProps {
  'data-field': string;
  'aria-invalid': true | undefined;
  'aria-describedby': string | undefined;
}

/** The id `fieldProps(key)` points `aria-describedby` at. */
export function fieldErrorId(key: string): string {
  return `field-error-${key.replace(/[^A-Za-z0-9_-]/g, '-')}`;
}

const FOCUSABLE = 'input:not([type="hidden"]):not([disabled]), textarea:not([disabled]), select:not([disabled]), button:not([disabled]), [tabindex]:not([tabindex="-1"])';

function focusField(keys: string[]) {
  if (typeof document === 'undefined') return;
  const els = keys
    .map((k) => document.querySelector<HTMLElement>(`[data-field="${CSS.escape(k)}"]`))
    .filter((el): el is HTMLElement => el != null);
  if (els.length === 0) return;
  // First in page order, not in rule order, so a form whose rules are
  // listed out of visual order still lands on the topmost problem.
  els.sort((a, b) => (a.compareDocumentPosition(b) & Node.DOCUMENT_POSITION_FOLLOWING ? -1 : 1));
  const el = els[0];
  const reduce = window.matchMedia?.('(prefers-reduced-motion: reduce)').matches;
  el.scrollIntoView({ block: 'center', behavior: reduce ? 'auto' : 'smooth' });
  const target = el.matches(FOCUSABLE) ? el : el.querySelector<HTMLElement>(FOCUSABLE);
  target?.focus({ preventScroll: true });
}

export function useRequiredFields(): {
  errors: Record<string, string>;
  check: (rules: FieldRules) => boolean;
  clear: (key: string) => void;
  fieldProps: (key: string) => FieldProps;
} {
  const [errors, setErrors] = useState<Record<string, string>>({});

  const check = useCallback((rules: FieldRules) => {
    const next: Record<string, string> = {};
    for (const [key, message] of Object.entries(rules)) {
      if (message) next[key] = message;
    }
    setErrors(next);
    const bad = Object.keys(next);
    // After React commits, so freshly rendered aria-invalid/messages are
    // in place and the scroll position accounts for them.
    if (bad.length > 0) requestAnimationFrame(() => focusField(bad));
    return bad.length === 0;
  }, []);

  const clear = useCallback((key: string) => {
    setErrors((prev) => {
      if (!(key in prev)) return prev;
      const next = { ...prev };
      delete next[key];
      return next;
    });
  }, []);

  const fieldProps = useCallback(
    (key: string): FieldProps => ({
      'data-field': key,
      'aria-invalid': errors[key] ? true : undefined,
      'aria-describedby': errors[key] ? fieldErrorId(key) : undefined,
    }),
    [errors],
  );

  return { errors, check, clear, fieldProps };
}

/**
 * The one-line message under a field. Renders nothing when `message` is
 * empty. Styled by the portal's `.field-error` class.
 */
export function FieldError({ id, message, className }: { id: string; message?: string | null; className?: string }): ReactElement | null {
  if (!message) return null;
  return createElement('p', { id, className: className ? `field-error ${className}` : 'field-error' }, message);
}

/** Shared message helpers, so every form words the same problem the same way. */
// Domain labels exclude '.', so each character has one way to match and the
// test stays linear (the old `[^\s@]+\.[^\s@]+` backtracked polynomially).
export const EMAIL_PATTERN = /^[^\s@]+@[^\s@.]+(?:\.[^\s@.]+)+$/;
const EMAIL_MAX_LENGTH = 254;

export function emailRule(value: string, emptyMessage = 'Enter your email'): string | null {
  const v = value.trim();
  if (!v) return emptyMessage;
  return v.length <= EMAIL_MAX_LENGTH && EMAIL_PATTERN.test(v) ? null : 'Enter a valid email address';
}

export function requiredRule(value: string | null | undefined, message: string): string | null {
  return value != null && value.trim() ? null : message;
}

export function minLengthRule(value: string, min: number, label = 'Password'): string | null {
  if (!value) return `Enter a ${label.toLowerCase()}`;
  return value.length >= min ? null : `${label} must be at least ${min} characters`;
}

export function codeRule(value: string, digits = 6): string | null {
  return new RegExp(`^\\d{${digits}}$`).test(value) ? null : `Enter the ${digits}-digit code`;
}
