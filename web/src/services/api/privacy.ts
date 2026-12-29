import { apiClient } from './client';

export interface PrivacySettings {
  enabled?: boolean;
  modelDir?: string;
  keywords?: string[];
  thresholds?: Record<string, number>;
  allowDegraded?: boolean;
  maxBytes?: number;
  concurrency?: number;
  timeoutMs?: number;
  restore?: boolean;
}

export interface PrivacyEvent {
  time: string;
  scan: string;
  hits: Record<string, number>;
  code?: string;
  protocol: string;
  requestId: string;
}

export interface PrivacyEventsResponse {
  events: PrivacyEvent[];
}

export const privacyApi = {
  getConfig: () => apiClient.get<PrivacySettings>('/privacy'),
  saveConfig: (value: PrivacySettings) => apiClient.put('/privacy', value),
  listEvents: () => apiClient.get<PrivacyEventsResponse>('/privacy/events')
};
