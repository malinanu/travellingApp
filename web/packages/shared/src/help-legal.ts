// Help centre FAQ and versioned legal documents, edited in the admin panel's
// Help centre & legal page (server/internal/http/help_legal.go).

import { ApiError } from './api';

export type LegalDocType = 'terms' | 'privacy' | 'vendor_terms';

export interface PublishedLegalDoc {
  type: LegalDocType;
  version: number;
  title: string;
  /** Markdown; render with renderMarkdown. */
  body: string;
  changeNote: string;
  publishedAt: string | null;
}

export interface PublicHelpArticle {
  id: string;
  category: string;
  question: string;
  /** Markdown. */
  answer: string;
}

/** Whether the signed-in user must accept a newer version (GET /me/legal). */
export interface MyLegalStatus {
  type: LegalDocType | '';
  required: boolean;
  currentVersion: number;
  acceptedVersion: number;
  title: string;
  changeNote: string;
}

interface Getter {
  get<T>(path: string): Promise<T>;
}

/** The newest published version, or null when none has been published yet
 * (callers then show their built-in copy). Other errors are thrown. */
export async function fetchPublishedLegal(api: Getter, type: LegalDocType): Promise<PublishedLegalDoc | null> {
  try {
    return await api.get<PublishedLegalDoc>(`/legal/${type}`);
  } catch (e) {
    if (e instanceof ApiError && e.status === 404) return null;
    throw e;
  }
}
