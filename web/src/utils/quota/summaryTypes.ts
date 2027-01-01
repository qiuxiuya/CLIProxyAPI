/**
 * Structural view of the quota store consumed by the summary helper, so the
 * helper stays decoupled from the concrete zustand store module.
 */

import type {
  AntigravityQuotaState,
  ClaudeQuotaState,
  CodexQuotaState,
  GeminiCliQuotaState,
  KimiQuotaState,
  ProviderBalanceState,
  XaiQuotaState,
} from '@/types';

export interface QuotaStoreShape {
  antigravityQuota?: Record<string, AntigravityQuotaState>;
  claudeQuota?: Record<string, ClaudeQuotaState>;
  codexQuota?: Record<string, CodexQuotaState>;
  geminiCliQuota?: Record<string, GeminiCliQuotaState>;
  kimiQuota?: Record<string, KimiQuotaState>;
  xaiQuota?: Record<string, XaiQuotaState>;
  providerBalance?: Record<string, ProviderBalanceState>;
}
