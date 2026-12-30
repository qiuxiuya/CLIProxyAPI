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

export const sanitizeApi = {
  getConfig: () => apiClient.get<SanitizeSettings>('/sanitize'),
  saveConfig: (value: SanitizeSettings) => apiClient.put<SanitizeSettings>('/sanitize', value),
  getModel: () => apiClient.get<SanitizeModelStatus>('/sanitize/model'),
  fetchModel: () => apiClient.post<SanitizeModelStatus>('/sanitize/model/fetch')
};
