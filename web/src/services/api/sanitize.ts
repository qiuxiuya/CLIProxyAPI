import { apiClient } from './client';

export interface SanitizeRule {
  kind: string;
  prefix?: string;
  regex?: string;
}

export interface SanitizeSettings {
  enabled?: boolean;
  secrets?: boolean;
  personal?: boolean;
  words?: string[];
  wordsAnyCase?: boolean;
  wordsWhole?: boolean;
  rules?: SanitizeRule[];
  kinds?: Record<string, boolean>;
  actions?: Record<string, string>;
  allow?: string[];
  shape?: boolean;
  noRestore?: boolean;
  maxBytes?: number;
  strict?: boolean;
  model?: boolean;
  modelDir?: string;
  minScore?: number;
  timeoutMs?: number;
  allowDegraded?: boolean;
}

export interface SanitizeModelStatus {
  name: string;
  installed: boolean;
  size: number;
  loaded: boolean;
}

export interface SanitizeValue {
  p: string;
  k: string;
  b: string;
  h?: string;
  l: number;
  n: number;
  a?: string;
}

export interface SanitizeRecord {
  key: string | number;
  t: string;
  path?: string;
  protocol?: string;
  model?: string;
  requestId?: string;
  n: number;
  values?: SanitizeValue[];
  blocked?: boolean;
  restored?: number;
  unresolved?: number;
  tookMs?: number;
}

export interface SanitizeRecordsResponse {
  records: SanitizeRecord[];
  more: boolean;
}

export interface SanitizeSummary {
  days: Array<{ day: string; requests: number; n: number; distinct: number }>;
  requests: number;
  n: number;
  distinct: number;
  warned?: number;
  blocked?: number;
  putBack?: number;
  notPutBack?: number;
  kinds: Array<{ name: string; n: number; distinct: number }>;
  values: Array<{ p: string; kind: string; by: string; head?: string; len: number; n: number; requests: number; last: string }>;
  since?: string;
}

export interface SanitizePreviewResponse {
  text: string;
  hits: Array<{ kind: string; by: string; action?: string; placeholder: string; head?: string; len: number }>;
  off: boolean;
}

export const sanitizeApi = {
  getConfig: () => apiClient.get<SanitizeSettings>('/sanitize'),
  saveConfig: (value: SanitizeSettings) => apiClient.put<SanitizeSettings>('/sanitize', value),
  getModel: () => apiClient.get<SanitizeModelStatus>('/sanitize/model'),
  fetchModel: () => apiClient.post<SanitizeModelStatus>('/sanitize/model/fetch'),
  getSummary: (days: number) => apiClient.get<SanitizeSummary>(`/sanitize/records/summary?days=${days}`),
  getRecords: (params: {
    before?: string;
    limit?: number;
    kind?: string;
    by?: string;
    blocked?: boolean;
    q?: string;
  }) => {
    const query = new URLSearchParams();
    if (params.before) query.set('before', params.before);
    if (params.limit) query.set('limit', String(params.limit));
    if (params.kind) query.set('kind', params.kind);
    if (params.by) query.set('by', params.by);
    if (params.blocked) query.set('blocked', '1');
    if (params.q) query.set('q', params.q);
    return apiClient.get<SanitizeRecordsResponse>(`/sanitize/records?${query.toString()}`);
  },
  getRecord: (key: string | number) => apiClient.get<SanitizeRecord>(`/sanitize/records/detail?key=${key}`),
  getValue: (placeholder: string) =>
    apiClient.get<{ value: string }>(`/sanitize/value?p=${encodeURIComponent(placeholder)}`),
  preview: (text: string) => apiClient.post<SanitizePreviewResponse>('/sanitize/preview', { text }),
  clearRecords: () => apiClient.post<{ cleared: boolean }>('/sanitize/records/clear')
};
