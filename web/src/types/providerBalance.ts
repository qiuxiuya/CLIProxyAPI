/**
 * Custom provider balance types.
 *
 * Mirrors the balance response produced by the backend `provider-balances`
 * management routes for OpenAI-compatible providers.
 */

export interface ProviderBalancePart {
  label?: string;
  text: string;
  percent?: number | null;
  total?: string;
  error?: string;
}

export interface ProviderBalance {
  name: string;
  base_url?: string;
  text?: string;
  parts?: ProviderBalancePart[];
  source?: 'configured' | 'known' | 'probe' | string;
  balance_url?: string;
  error?: string;
  status?: number;
  observed_at?: string;
}

export interface ProviderBalancesResponse {
  providers: ProviderBalance[];
  updated_at?: string;
}

export interface ProviderBalanceState {
  status: 'idle' | 'loading' | 'success' | 'error';
  text: string;
  parts: ProviderBalancePart[];
  source?: string;
  balanceUrl?: string;
  error?: string;
  errorStatus?: number;
  observedAt?: string;
}
