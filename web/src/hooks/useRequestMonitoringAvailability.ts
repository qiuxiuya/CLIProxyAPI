import { useEffect, useMemo, useState } from 'react';
import {
  isUsageServiceId,
  normalizeUsageServiceBase,
  usageServiceApi,
} from '@/services/api/usageService';
import { useAuthStore, useUsageServiceStore } from '@/stores';
import { detectApiBaseFromLocation } from '@/utils/connection';

export type RequestMonitoringUnavailableReason =
  | 'checking'
  | 'service_not_configured'
  | 'service_unavailable'
  | 'monitoring_disabled';

export interface RequestMonitoringAvailability {
  checking: boolean;
  available: boolean;
  serviceBase: string;
  reason: RequestMonitoringUnavailableReason | '';
}

// Keep the last resolved availability so the sidebar does not wait for the
// detection requests on every mount.
let cachedAvailability: RequestMonitoringAvailability | null = null;

export function useRequestMonitoringAvailability(): RequestMonitoringAvailability {
  const apiBase = useAuthStore((state) => state.apiBase);
  const managementKey = useAuthStore((state) => state.managementKey);
  const usageServiceEnabled = useUsageServiceStore((state) => state.enabled);
  const usageServiceBase = useUsageServiceStore((state) => state.serviceBase);
  const usageServiceRevision = useUsageServiceStore((state) => state.revision);
  const [state, setState] = useState<RequestMonitoringAvailability>(() => {
    if (cachedAvailability) {
      return { ...cachedAvailability, checking: true };
    }
    return {
      checking: true,
      available: false,
      serviceBase: '',
      reason: 'checking',
    };
  });

  const candidates = useMemo(() => {
    return Array.from(
      new Set(
        [
          // Prefer the current server so the embedded usage service is detected
          // without waiting on a stale external Usage Service base.
          apiBase,
          detectApiBaseFromLocation(),
          usageServiceEnabled && usageServiceBase ? usageServiceBase : '',
        ]
          .map((value) => normalizeUsageServiceBase(value || ''))
          .filter(Boolean)
      )
    );
  }, [apiBase, usageServiceBase, usageServiceEnabled]);

  useEffect(() => {
    let cancelled = false;

    const detect = async () => {
      if (!managementKey || candidates.length === 0) {
        setState({
          checking: false,
          available: false,
          serviceBase: '',
          reason: 'service_not_configured',
        });
        return;
      }

      // Keep a previously detected service visible while re-checking so config
      // syncs do not make the monitoring navigation item flicker in and out.
      setState((current) => ({
        ...current,
        checking: true,
        reason: current.available ? current.reason : 'checking',
      }));
      const hasConfiguredUsageService = Boolean(usageServiceEnabled && usageServiceBase);

      for (const candidate of candidates) {
        try {
          const info = await usageServiceApi.getInfo(candidate);
          if (!isUsageServiceId(info.service)) {
            continue;
          }
          const response = await usageServiceApi.getManagerConfig(candidate, managementKey);
          const collectorEnabled = response.config.collector?.enabled !== false;
          const hasCPAConnection = Boolean(
            response.config.cpaConnection?.cpaBaseUrl &&
              response.config.cpaConnection?.managementKey
          );
          if (cancelled) return;
          setState({
            checking: false,
            available: collectorEnabled && hasCPAConnection,
            serviceBase: candidate,
            reason: !collectorEnabled
              ? 'monitoring_disabled'
              : hasCPAConnection
                ? ''
                : 'service_not_configured',
          });
          return;
        } catch {
          // A regular CPA panel or an unreachable external Usage Service is handled below.
        }
      }

      if (cancelled) return;
      setState({
        checking: false,
        available: false,
        serviceBase: '',
        reason: hasConfiguredUsageService ? 'service_unavailable' : 'service_not_configured',
      });
    };

    void detect();

    return () => {
      cancelled = true;
    };
  }, [candidates, managementKey, usageServiceBase, usageServiceEnabled, usageServiceRevision]);

  useEffect(() => {
    if (!state.checking) {
      cachedAvailability = state;
    }
  }, [state]);

  return state;
}
