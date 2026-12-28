import {
  isEmbeddedUsageService,
  isUsageServiceId,
  type UsageServiceInfo,
} from '@/services/api/usageService';

export const resolveUsageServiceLoginMode = (info?: UsageServiceInfo | null) => {
  const hostedByUsageService = isUsageServiceId(info?.service);
  const embedded = isEmbeddedUsageService(info);
  return {
    hostedByUsageService,
    embedded,
    // Embedded panels are always ready to use and must never show the setup wizard.
    usageServiceNeedsSetup: hostedByUsageService && !embedded && info?.configured !== true,
  };
};
