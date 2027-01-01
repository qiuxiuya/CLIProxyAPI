/**
 * Aggregate remaining-allowance summary for the sidebar.
 *
 * Derives the lowest remaining percentage across the cached OAuth quota
 * states (codex, claude, antigravity, gemini-cli, kimi, xai) and exposes the
 * first available custom-provider balance text. Returns nulls when nothing is
 * loaded yet so the sidebar can hide the badge entirely.
 */

import type { QuotaStoreShape } from './summaryTypes';

export interface RemainingSummary {
  /** Lowest remaining percent across every loaded window, 0-100. */
  percent: number | null;
  /** First successful custom provider balance text, e.g. "$12.34". */
  balanceText: string | null;
}

const clampPercent = (value: number): number => Math.max(0, Math.min(100, value));

const minOf = (values: number[]): number | null => {
  if (values.length === 0) return null;
  return values.reduce((min, value) => (value < min ? value : min), values[0]);
};

export const summarizeRemaining = (store: QuotaStoreShape): RemainingSummary => {
  const percents: number[] = [];

  Object.values(store.codexQuota ?? {}).forEach((state) => {
    if (state.status !== 'success') return;
    state.windows.forEach((window) => {
      if (typeof window.usedPercent === 'number' && Number.isFinite(window.usedPercent)) {
        percents.push(clampPercent(100 - window.usedPercent));
      }
    });
  });

  Object.values(store.claudeQuota ?? {}).forEach((state) => {
    if (state.status !== 'success') return;
    state.windows.forEach((window) => {
      if (typeof window.usedPercent === 'number' && Number.isFinite(window.usedPercent)) {
        percents.push(clampPercent(100 - window.usedPercent));
      }
    });
  });

  Object.values(store.antigravityQuota ?? {}).forEach((state) => {
    if (state.status !== 'success') return;
    state.groups.forEach((group) => {
      if (typeof group.remainingFraction === 'number' && Number.isFinite(group.remainingFraction)) {
        percents.push(clampPercent(group.remainingFraction * 100));
      }
    });
  });

  Object.values(store.geminiCliQuota ?? {}).forEach((state) => {
    if (state.status !== 'success') return;
    state.buckets.forEach((bucket) => {
      if (typeof bucket.remainingFraction === 'number' && Number.isFinite(bucket.remainingFraction)) {
        percents.push(clampPercent(bucket.remainingFraction * 100));
      }
    });
  });

  Object.values(store.kimiQuota ?? {}).forEach((state) => {
    if (state.status !== 'success') return;
    state.rows.forEach((row) => {
      if (row.limit > 0) {
        percents.push(clampPercent(((row.limit - row.used) / row.limit) * 100));
      }
    });
  });

  Object.values(store.xaiQuota ?? {}).forEach((state) => {
    if (state.status !== 'success') return;
    const usedPercent = state.billing?.usedPercent;
    if (typeof usedPercent === 'number' && Number.isFinite(usedPercent)) {
      percents.push(clampPercent(100 - usedPercent));
    }
  });

  let balanceText: string | null = null;
  Object.values(store.providerBalance ?? {}).forEach((state) => {
    if (balanceText !== null) return;
    if (state.status === 'success' && state.text) {
      balanceText = state.text;
    }
  });

  return { percent: minOf(percents), balanceText };
};

const MAX_BADGE_LENGTH = 14;

/** Formats the summary as a compact sidebar badge label, or null to hide. */
export const formatRemainingBadge = (summary: RemainingSummary): string | null => {
  if (summary.percent !== null) {
    return `${Math.round(summary.percent)}%`;
  }
  if (!summary.balanceText) return null;
  const text = summary.balanceText.trim();
  if (!text) return null;
  // Several labeled amounts join with " · "; the badge shows only the first.
  const first = text.split('·')[0]?.trim() || text;
  return first.length > MAX_BADGE_LENGTH ? `${first.slice(0, MAX_BADGE_LENGTH - 1)}…` : first;
};
