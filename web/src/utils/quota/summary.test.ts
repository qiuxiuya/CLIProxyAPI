import { describe, expect, it } from 'vitest';
import { formatRemainingBadge, summarizeRemaining } from './summary';

describe('summarizeRemaining', () => {
  it('returns nulls when nothing is loaded', () => {
    const summary = summarizeRemaining({});
    expect(summary.percent).toBeNull();
    expect(summary.balanceText).toBeNull();
    expect(formatRemainingBadge(summary)).toBeNull();
  });

  it('picks the lowest remaining percent across codex windows', () => {
    const summary = summarizeRemaining({
      codexQuota: {
        a: {
          status: 'success',
          windows: [
            { id: 'p', label: '5h', usedPercent: 20, resetLabel: '' },
            { id: 's', label: 'weekly', usedPercent: 75, resetLabel: '' }
          ]
        }
      }
    });
    expect(summary.percent).toBeCloseTo(25, 5);
    expect(formatRemainingBadge(summary)).toBe('25%');
  });

  it('computes kimi remaining from limit and used', () => {
    const summary = summarizeRemaining({
      kimiQuota: {
        a: { status: 'success', rows: [{ id: 'r', used: 40, limit: 50 }] }
      }
    });
    expect(summary.percent).toBeCloseTo(20, 5);
  });

  it('uses xai billing used percent', () => {
    const summary = summarizeRemaining({
      xaiQuota: {
        a: {
          status: 'success',
          billing: {
            monthlyLimitCents: 100,
            usedCents: 10,
            onDemandCapCents: 0,
            usedPercent: 10
          }
        }
      }
    });
    expect(summary.percent).toBeCloseTo(90, 5);
  });

  it('keeps the badge to the first amount of a multi-part balance', () => {
    const summary = summarizeRemaining({
      providerBalance: {
        relay: { status: 'success', text: '5h 0% · week 3.4% · $70.00', parts: [] }
      }
    });
    expect(formatRemainingBadge(summary)).toBe('5h 0%');
  });

  it('truncates an overlong badge label', () => {
    const summary = summarizeRemaining({
      providerBalance: {
        relay: { status: 'success', text: '1234567890abcdef', parts: [] }
      }
    });
    const badge = formatRemainingBadge(summary);
    expect(badge && badge.length).toBeLessThanOrEqual(14);
  });

  it('falls back to the first provider balance text', () => {
    const summary = summarizeRemaining({
      providerBalance: {
        relay: { status: 'success', text: '$12.34', parts: [] },
        other: { status: 'success', text: '$99.00', parts: [] }
      }
    });
    expect(summary.percent).toBeNull();
    expect(summary.balanceText).toBe('$12.34');
    expect(formatRemainingBadge(summary)).toBe('$12.34');
  });

  it('ignores error states', () => {
    const summary = summarizeRemaining({
      providerBalance: { relay: { status: 'error', text: '', parts: [], error: 'boom' } }
    });
    expect(summary.balanceText).toBeNull();
  });
});
