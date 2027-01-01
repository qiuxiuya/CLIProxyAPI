import { useCallback, useMemo, useReducer } from 'react';
import { isMap, parse as parseYaml, parseDocument } from 'yaml';
import type {
  DisableImageGenerationMode,
  PayloadFilterRule,
  PayloadHeaderEntry,
  PayloadParamEntry,
  PayloadParamValueType,
  PayloadRule,
  VisualConfigValues,
  VisualConfigValidationErrors,
  PayloadParamValidationErrorCode,
} from '@/types/visualConfig';
import { DEFAULT_VISUAL_VALUES } from '@/types/visualConfig';

function asRecord(value: unknown): Record<string, unknown> | null {
  if (value === null || typeof value !== 'object' || Array.isArray(value)) return null;
  return value as Record<string, unknown>;
}

function extractApiKeyValue(raw: unknown): string | null {
  if (typeof raw === 'string') {
    const trimmed = raw.trim();
    return trimmed ? trimmed : null;
  }

  const record = asRecord(raw);
  if (!record) return null;

  const candidates = [record['api-key'], record.apiKey, record.key, record.Key];
  for (const candidate of candidates) {
    if (typeof candidate === 'string') {
      const trimmed = candidate.trim();
      if (trimmed) return trimmed;
    }
  }

  return null;
}

function parseApiKeysText(raw: unknown): string {
  if (!Array.isArray(raw)) return '';

  const keys: string[] = [];
  for (const item of raw) {
    const key = extractApiKeyValue(item);
    if (key) keys.push(key);
  }
  return keys.join('\n');
}

type YamlDocument = ReturnType<typeof parseDocument>;
type YamlPath = string[];

// v8 layouts group settings under sections (`server`, `access`, `observability`, ...),
// while legacy flat files keep them at the root. Each editable field records both
// spellings; reads prefer the v8 location by presence (explicit false/0/empty included)
// and writes update whichever spelling the document already uses.
type ConfigPathPair = { v8: YamlPath; legacy: YamlPath };

const CONFIG_PATHS = {
  host: { v8: ['server', 'host'], legacy: ['host'] },
  port: { v8: ['server', 'port'], legacy: ['port'] },
  tls: { v8: ['server', 'tls'], legacy: ['tls'] },
  commercialMode: { v8: ['server', 'commercial-mode'], legacy: ['commercial-mode'] },
  management: { v8: ['management'], legacy: ['remote-management'] },
  apiKeys: { v8: ['access', 'api-keys'], legacy: ['api-keys'] },
  authDir: { v8: ['oauth', 'auth-dir'], legacy: ['auth-dir'] },
  authAutoRefreshWorkers: {
    v8: ['oauth', 'auth-auto-refresh-workers'],
    legacy: ['auth-auto-refresh-workers']
  },
  wsAuth: { v8: ['oauth', 'providers', 'aistudio', 'ws-auth'], legacy: ['ws-auth'] },
  codexHeaderDefaults: {
    v8: ['oauth', 'providers', 'codex', 'header-defaults'],
    legacy: ['codex-header-defaults']
  },
  claudeHeaderDefaults: {
    v8: ['upstream', 'claude', 'header-defaults'],
    legacy: ['claude-header-defaults']
  },
  antigravitySignatureCacheEnabled: {
    v8: ['oauth', 'providers', 'antigravity', 'signature-cache-enabled'],
    legacy: ['antigravity-signature-cache-enabled']
  },
  antigravitySignatureBypassStrict: {
    v8: ['oauth', 'providers', 'antigravity', 'signature-bypass-strict'],
    legacy: ['antigravity-signature-bypass-strict']
  },
  antigravityCredits: {
    v8: ['oauth', 'providers', 'antigravity', 'antigravity-credits'],
    legacy: ['quota-exceeded', 'antigravity-credits']
  },
  debug: { v8: ['observability', 'logs', 'debug'], legacy: ['debug'] },
  loggingToFile: { v8: ['observability', 'logs', 'logging-to-file'], legacy: ['logging-to-file'] },
  logsMaxTotalSizeMb: {
    v8: ['observability', 'logs', 'logs-max-total-size-mb'],
    legacy: ['logs-max-total-size-mb']
  },
  errorLogsMaxFiles: {
    v8: ['observability', 'logs', 'error-logs-max-files'],
    legacy: ['error-logs-max-files']
  },
  usageStatisticsEnabled: {
    v8: ['observability', 'usage', 'usage-statistics-enabled'],
    legacy: ['usage-statistics-enabled']
  },
  redisUsageQueueRetentionSeconds: {
    v8: ['observability', 'usage', 'redis-usage-queue-retention-seconds'],
    legacy: ['redis-usage-queue-retention-seconds']
  },
  proxyUrl: { v8: ['requests', 'proxy-url'], legacy: ['proxy-url'] },
  passthroughHeaders: { v8: ['requests', 'passthrough-headers'], legacy: ['passthrough-headers'] },
  nonstreamKeepaliveInterval: {
    v8: ['requests', 'nonstream-keepalive-interval'],
    legacy: ['nonstream-keepalive-interval']
  },
  streaming: { v8: ['requests', 'streaming'], legacy: ['streaming'] },
  payload: { v8: ['requests', 'payload'], legacy: ['payload'] },
  forceModelPrefix: { v8: ['routing', 'force-model-prefix'], legacy: ['force-model-prefix'] },
  requestRetry: { v8: ['routing', 'retry', 'request-retry'], legacy: ['request-retry'] },
  maxRetryCredentials: {
    v8: ['routing', 'retry', 'max-retry-credentials'],
    legacy: ['max-retry-credentials']
  },
  maxRetryInterval: { v8: ['routing', 'retry', 'max-retry-interval'], legacy: ['max-retry-interval'] },
  disableCooling: { v8: ['routing', 'cooldown', 'disable-cooling'], legacy: ['disable-cooling'] },
  disableImageGeneration: {
    v8: ['multimedia', 'disable-image-generation'],
    legacy: ['disable-image-generation']
  }
} satisfies Record<string, ConfigPathPair>;

// Removed setting with no v8 location; legacy files may still carry it.
const GEMINI_CLI_ENDPOINT_PATH: YamlPath = ['enable-gemini-cli-endpoint'];

const V8_ONLY_ROOTS = [
  'server',
  'access',
  'management',
  'requests',
  'upstream',
  'observability',
  'multimedia',
  'oauth',
  'client',
  'credentials',
  'models',
  'sanitize'
];

function isV8ConfigDocument(doc: YamlDocument): boolean {
  const version = doc.getIn(['config-version']);
  if (version === 8 || version === '8') return true;
  // A root-level `api-keys` mapping is the v8 grouped-credential layout;
  // a sequence there is the legacy client-key list.
  if (isMap(doc.getIn(['api-keys'], true))) return true;
  if (doc.hasIn(['access'])) return true;
  return V8_ONLY_ROOTS.some((root) => doc.hasIn([root]));
}

function readAtPath(
  record: Record<string, unknown>,
  path: YamlPath
): { found: boolean; value: unknown } {
  let current: unknown = record;
  for (let index = 0; index < path.length; index += 1) {
    const container = asRecord(current);
    if (!container) return { found: false, value: undefined };
    const key = path[index];
    if (!Object.prototype.hasOwnProperty.call(container, key)) {
      return { found: false, value: undefined };
    }
    current = container[key];
    if (index === path.length - 1) return { found: true, value: current };
  }
  return { found: false, value: undefined };
}

function readConfigValue(
  record: Record<string, unknown>,
  pair: ConfigPathPair
): { found: boolean; value: unknown } {
  const v8 = readAtPath(record, pair.v8);
  if (v8.found) return v8;
  return readAtPath(record, pair.legacy);
}

function readConfigRecord(
  record: Record<string, unknown>,
  pair: ConfigPathPair
): Record<string, unknown> | null {
  return asRecord(readConfigValue(record, pair).value);
}

function readConfigString(record: Record<string, unknown>, pair: ConfigPathPair): string {
  const { found, value } = readConfigValue(record, pair);
  if (!found || value === undefined || value === null) return '';
  return typeof value === 'string' ? value : String(value);
}

function readConfigBoolean(
  record: Record<string, unknown>,
  pair: ConfigPathPair,
  fallback = false
): boolean {
  const { found, value } = readConfigValue(record, pair);
  if (!found) return fallback;
  return Boolean(value);
}

function readNestedString(record: Record<string, unknown> | null, keys: YamlPath): string {
  if (!record) return '';
  const { value } = readAtPath(record, keys);
  return typeof value === 'string' ? value : '';
}

function readNestedBoolean(
  record: Record<string, unknown> | null,
  keys: YamlPath,
  fallback = false
): boolean {
  if (!record) return fallback;
  const { found, value } = readAtPath(record, keys);
  if (!found) return fallback;
  return Boolean(value);
}

function resolveDocPath(doc: YamlDocument, pair: ConfigPathPair, preferV8: boolean): YamlPath {
  if (doc.hasIn(pair.v8)) return pair.v8;
  if (doc.hasIn(pair.legacy)) return pair.legacy;
  return preferV8 ? pair.v8 : pair.legacy;
}

function resolveApiKeysText(parsed: Record<string, unknown>): string {
  const v8Keys = readAtPath(parsed, CONFIG_PATHS.apiKeys.v8);
  if (v8Keys.found && Array.isArray(v8Keys.value)) {
    return parseApiKeysText(v8Keys.value);
  }

  // Legacy root list; a mapping at this root is grouped provider credentials, not client keys.
  const legacyKeys = readAtPath(parsed, CONFIG_PATHS.apiKeys.legacy);
  if (legacyKeys.found && Array.isArray(legacyKeys.value)) {
    return parseApiKeysText(legacyKeys.value);
  }

  const auth = asRecord(parsed.auth);
  const providers = asRecord(auth?.providers);
  const configApiKeyProvider = asRecord(providers?.['config-api-key']);
  if (!configApiKeyProvider) return '';

  if (Object.prototype.hasOwnProperty.call(configApiKeyProvider, 'api-key-entries')) {
    return parseApiKeysText(configApiKeyProvider['api-key-entries']);
  }

  return parseApiKeysText(configApiKeyProvider['api-keys']);
}

function docHas(doc: YamlDocument, path: YamlPath): boolean {
  return doc.hasIn(path);
}

function ensureMapInDoc(doc: YamlDocument, path: YamlPath): void {
  const existing = doc.getIn(path, true);
  if (isMap(existing)) return;
  // Use a YAML node here; plain objects are not treated as collections by subsequent `setIn`.
  doc.setIn(path, doc.createNode({}));
}

function deleteIfMapEmpty(doc: YamlDocument, path: YamlPath): void {
  const value = doc.getIn(path, true);
  if (!isMap(value)) return;
  if (value.items.length === 0) doc.deleteIn(path);
}

// After removing a nested field (e.g. access.api-keys), drop container maps that became empty.
function deleteEmptyAncestors(doc: YamlDocument, path: YamlPath): void {
  for (let depth = path.length - 1; depth > 0; depth -= 1) {
    const parentPath = path.slice(0, depth);
    const before = doc.getIn(parentPath, true);
    if (!isMap(before) || before.items.length !== 0) return;
    doc.deleteIn(parentPath);
  }
}

function setBooleanInDoc(doc: YamlDocument, path: YamlPath, value: boolean): void {
  if (value) {
    doc.setIn(path, true);
    return;
  }
  if (docHas(doc, path)) doc.setIn(path, false);
}

function shouldWriteManagedField(
  doc: YamlDocument,
  path: YamlPath,
  dirtyFields: Set<string>,
  dirtyKey: string
): boolean {
  // Optional fields managed by the visual editor must not be created during unrelated saves.
  // Only materialize them when the YAML already had the key or the user changed that field.
  // Use this guard for future optional visual-editor fields instead of unconditional `setIn`.
  return docHas(doc, path) || dirtyFields.has(dirtyKey);
}

function setStringInDoc(doc: YamlDocument, path: YamlPath, value: unknown): void {
  const safe = typeof value === 'string' ? value : '';
  const trimmed = safe.trim();
  if (trimmed !== '') {
    doc.setIn(path, safe);
    return;
  }
  // Preserve existing empty-string keys to avoid dropping template blocks/comments.
  // Only keep the key when it already exists in the YAML.
  if (docHas(doc, path)) {
    doc.setIn(path, '');
  }
}

function setIntFromStringInDoc(doc: YamlDocument, path: YamlPath, value: unknown): void {
  const safe = typeof value === 'string' ? value : '';
  const trimmed = safe.trim();
  if (trimmed === '') {
    if (docHas(doc, path)) doc.deleteIn(path);
    return;
  }

  if (!/^-?\d+$/.test(trimmed)) {
    return;
  }

  const parsed = Number(trimmed);
  if (Number.isFinite(parsed)) {
    doc.setIn(path, parsed);
    return;
  }
}

function setDisableImageGenerationInDoc(
  doc: YamlDocument,
  path: YamlPath,
  value: DisableImageGenerationMode
): void {
  if (value === 'chat') {
    doc.setIn(path, 'chat');
    return;
  }

  if (value === 'true') {
    doc.setIn(path, true);
    return;
  }

  if (docHas(doc, path)) doc.setIn(path, false);
}

function getNonNegativeIntegerError(value: string): 'non_negative_integer' | undefined {
  const trimmed = value.trim();
  if (!trimmed) return undefined;
  if (!/^-?\d+$/.test(trimmed)) return 'non_negative_integer';
  return Number(trimmed) >= 0 ? undefined : 'non_negative_integer';
}

function getPortError(value: string): 'port_range' | undefined {
  const trimmed = value.trim();
  if (!trimmed) return undefined;
  if (!/^\d+$/.test(trimmed)) return 'port_range';
  const parsed = Number(trimmed);
  return parsed >= 1 && parsed <= 65535 ? undefined : 'port_range';
}

function getRedisUsageQueueRetentionError(
  value: string
): 'retention_seconds_range' | undefined {
  const trimmed = value.trim();
  if (!trimmed) return undefined;
  if (!/^\d+$/.test(trimmed)) return 'retention_seconds_range';
  const parsed = Number(trimmed);
  return parsed >= 0 && parsed <= 3600 ? undefined : 'retention_seconds_range';
}

export function getVisualConfigValidationErrors(
  values: VisualConfigValues
): VisualConfigValidationErrors {
  return {
    port: getPortError(values.port),
    errorLogsMaxFiles: getNonNegativeIntegerError(values.errorLogsMaxFiles),
    logsMaxTotalSizeMb: getNonNegativeIntegerError(values.logsMaxTotalSizeMb),
    redisUsageQueueRetentionSeconds: getRedisUsageQueueRetentionError(
      values.redisUsageQueueRetentionSeconds
    ),
    requestRetry: getNonNegativeIntegerError(values.requestRetry),
    maxRetryCredentials: getNonNegativeIntegerError(values.maxRetryCredentials),
    maxRetryInterval: getNonNegativeIntegerError(values.maxRetryInterval),
    authAutoRefreshWorkers: getNonNegativeIntegerError(values.authAutoRefreshWorkers),
    'streaming.keepaliveSeconds': getNonNegativeIntegerError(values.streaming.keepaliveSeconds),
    'streaming.bootstrapRetries': getNonNegativeIntegerError(values.streaming.bootstrapRetries),
    'streaming.nonstreamKeepaliveInterval': getNonNegativeIntegerError(
      values.streaming.nonstreamKeepaliveInterval
    ),
  };
}

export function getPayloadParamValidationError(
  param: PayloadParamEntry
): PayloadParamValidationErrorCode | undefined {
  const trimmedValue = param.value.trim();

  switch (param.valueType) {
    case 'number': {
      if (!trimmedValue) return 'payload_invalid_number';
      const parsed = Number(trimmedValue);
      return Number.isFinite(parsed) ? undefined : 'payload_invalid_number';
    }
    case 'boolean': {
      const normalized = trimmedValue.toLowerCase();
      return normalized === 'true' || normalized === 'false'
        ? undefined
        : 'payload_invalid_boolean';
    }
    case 'json': {
      if (!trimmedValue) return 'payload_invalid_json';
      try {
        JSON.parse(param.value);
        return undefined;
      } catch {
        return 'payload_invalid_json';
      }
    }
    default:
      return undefined;
  }
}

function hasPayloadParamValidationErrors(rules: PayloadRule[]): boolean {
  return rules.some(
    (rule) =>
      rule.params.some((param) => Boolean(getPayloadParamValidationError(param))) ||
      rule.models.some(
        (model) =>
          (model.match ?? []).some((param) => Boolean(getPayloadParamValidationError(param))) ||
          (model.notMatch ?? []).some((param) => Boolean(getPayloadParamValidationError(param)))
      )
  );
}

function deepClone<T>(value: T): T {
  if (typeof structuredClone === 'function') return structuredClone(value);
  return JSON.parse(JSON.stringify(value)) as T;
}

function arePayloadModelEntriesEqual(
  left: PayloadRule['models'],
  right: PayloadRule['models']
): boolean {
  if (left === right) return true;
  if (left.length !== right.length) return false;
  for (let i = 0; i < left.length; i += 1) {
    const a = left[i];
    const b = right[i];
    if (!a || !b) return false;
    if (
      a.id !== b.id ||
      a.name !== b.name ||
      a.protocol !== b.protocol ||
      a.fromProtocol !== b.fromProtocol
    ) {
      return false;
    }
    if (!arePayloadHeaderEntriesEqual(a.headers, b.headers)) return false;
    if (!arePayloadParamEntriesEqual(a.match ?? [], b.match ?? [])) return false;
    if (!arePayloadParamEntriesEqual(a.notMatch ?? [], b.notMatch ?? [])) return false;
    if (!areStringArraysEqual(a.exist, b.exist)) return false;
    if (!areStringArraysEqual(a.notExist, b.notExist)) return false;
  }
  return true;
}

function arePayloadParamEntriesEqual(
  left: PayloadRule['params'],
  right: PayloadRule['params']
): boolean {
  if (left === right) return true;
  if (left.length !== right.length) return false;
  for (let i = 0; i < left.length; i += 1) {
    const a = left[i];
    const b = right[i];
    if (!a || !b) return false;
    if (a.id !== b.id || a.path !== b.path || a.valueType !== b.valueType || a.value !== b.value) {
      return false;
    }
  }
  return true;
}

function arePayloadHeaderEntriesEqual(
  left: PayloadHeaderEntry[] | undefined,
  right: PayloadHeaderEntry[] | undefined
): boolean {
  const leftEntries = left ?? [];
  const rightEntries = right ?? [];
  if (leftEntries === rightEntries) return true;
  if (leftEntries.length !== rightEntries.length) return false;
  for (let i = 0; i < leftEntries.length; i += 1) {
    const a = leftEntries[i];
    const b = rightEntries[i];
    if (!a || !b) return false;
    if (a.id !== b.id || a.name !== b.name || a.value !== b.value) return false;
  }
  return true;
}

function areStringArraysEqual(left: string[] | undefined, right: string[] | undefined): boolean {
  const leftItems = left ?? [];
  const rightItems = right ?? [];
  if (leftItems === rightItems) return true;
  if (leftItems.length !== rightItems.length) return false;
  for (let i = 0; i < leftItems.length; i += 1) {
    if (leftItems[i] !== rightItems[i]) return false;
  }
  return true;
}

function arePayloadRulesEqual(left: PayloadRule[], right: PayloadRule[]): boolean {
  if (left === right) return true;
  if (left.length !== right.length) return false;
  for (let i = 0; i < left.length; i += 1) {
    const a = left[i];
    const b = right[i];
    if (!a || !b) return false;
    if (a.id !== b.id) return false;
    if (!arePayloadModelEntriesEqual(a.models, b.models)) return false;
    if (!arePayloadParamEntriesEqual(a.params, b.params)) return false;
  }
  return true;
}

function arePayloadFilterRulesEqual(
  left: PayloadFilterRule[],
  right: PayloadFilterRule[]
): boolean {
  if (left === right) return true;
  if (left.length !== right.length) return false;
  for (let i = 0; i < left.length; i += 1) {
    const a = left[i];
    const b = right[i];
    if (!a || !b) return false;
    if (a.id !== b.id) return false;
    if (!arePayloadModelEntriesEqual(a.models, b.models)) return false;
    if (a.params.length !== b.params.length) return false;
    for (let j = 0; j < a.params.length; j += 1) {
      if (a.params[j] !== b.params[j]) return false;
    }
  }
  return true;
}

function parsePayloadParamValue(raw: unknown): { valueType: PayloadParamValueType; value: string } {
  if (typeof raw === 'number') {
    return { valueType: 'number', value: String(raw) };
  }

  if (typeof raw === 'boolean') {
    return { valueType: 'boolean', value: String(raw) };
  }

  if (raw === null || typeof raw === 'object') {
    try {
      const json = JSON.stringify(raw, null, 2);
      return { valueType: 'json', value: json ?? 'null' };
    } catch {
      return { valueType: 'json', value: String(raw) };
    }
  }

  return { valueType: 'string', value: String(raw ?? '') };
}

function parseRawPayloadParamValue(raw: unknown): string {
  if (typeof raw === 'string') return raw;

  try {
    const json = JSON.stringify(raw, null, 2);
    return json ?? '';
  } catch {
    return String(raw ?? '');
  }
}

function parsePayloadProtocol(raw: unknown): string | undefined {
  if (typeof raw !== 'string') return undefined;
  return raw.trim() ? raw : undefined;
}

function parseDisableImageGenerationMode(raw: unknown): DisableImageGenerationMode {
  if (raw === true) return 'true';
  if (typeof raw === 'string') {
    const normalized = raw.trim().toLowerCase();
    if (normalized === 'true') return 'true';
    if (normalized === 'chat') return 'chat';
  }
  return 'false';
}

function parsePayloadHeaders(raw: unknown, idPrefix: string): PayloadHeaderEntry[] {
  const record = asRecord(raw);
  if (!record) return [];

  return Object.entries(record).map(([name, value], index) => ({
    id: `${idPrefix}-header-${index}`,
    name,
    value: String(value ?? ''),
  }));
}

function parsePayloadConditions(raw: unknown, idPrefix: string): PayloadParamEntry[] {
  if (!Array.isArray(raw)) return [];

  const entries: PayloadParamEntry[] = [];
  raw.forEach((item, itemIndex) => {
    const record = asRecord(item);
    if (!record) {
      if (typeof item === 'string') {
        entries.push({
          id: `${idPrefix}-condition-${itemIndex}-0`,
          path: item,
          valueType: 'string',
          value: '',
        });
      }
      return;
    }

    Object.entries(record).forEach(([path, value], valueIndex) => {
      const parsedValue = parsePayloadParamValue(value);
      entries.push({
        id: `${idPrefix}-condition-${itemIndex}-${valueIndex}`,
        path,
        valueType: parsedValue.valueType,
        value: parsedValue.value,
      });
    });
  });

  return entries;
}

function parseStringList(raw: unknown): string[] {
  return Array.isArray(raw) ? raw.map((item) => String(item ?? '').trim()).filter(Boolean) : [];
}

function deleteLegacyApiKeysProvider(doc: YamlDocument): void {
  if (docHas(doc, ['auth', 'providers', 'config-api-key', 'api-key-entries'])) {
    doc.deleteIn(['auth', 'providers', 'config-api-key', 'api-key-entries']);
  }
  if (docHas(doc, ['auth', 'providers', 'config-api-key', 'api-keys'])) {
    doc.deleteIn(['auth', 'providers', 'config-api-key', 'api-keys']);
  }
  deleteIfMapEmpty(doc, ['auth', 'providers', 'config-api-key']);
  deleteIfMapEmpty(doc, ['auth', 'providers']);
  deleteIfMapEmpty(doc, ['auth']);
}

function parsePayloadModelEntries(raw: unknown, idPrefix: string): PayloadRule['models'] {
  if (!Array.isArray(raw)) return [];

  return raw.map((model, modelIndex) => {
    const modelRecord = asRecord(model);
    const nameRaw =
      typeof model === 'string' ? model : (modelRecord?.name ?? modelRecord?.id ?? '');
    const name = typeof nameRaw === 'string' ? nameRaw : String(nameRaw ?? '');
    const modelId = `${idPrefix}-${modelIndex}`;

    return {
      id: modelId,
      name,
      protocol: parsePayloadProtocol(modelRecord?.protocol),
      fromProtocol: parsePayloadProtocol(modelRecord?.['from-protocol']),
      headers: parsePayloadHeaders(modelRecord?.headers, modelId),
      match: parsePayloadConditions(modelRecord?.match, `${modelId}-match`),
      notMatch: parsePayloadConditions(modelRecord?.['not-match'], `${modelId}-not-match`),
      exist: parseStringList(modelRecord?.exist),
      notExist: parseStringList(modelRecord?.['not-exist']),
    };
  });
}

function parsePayloadRules(rules: unknown): PayloadRule[] {
  if (!Array.isArray(rules)) return [];

  return rules.map((rule, index) => {
    const record = asRecord(rule) ?? {};

    const models = parsePayloadModelEntries(record.models, `model-${index}`);

    const paramsRecord = asRecord(record.params);
    const params = paramsRecord
      ? Object.entries(paramsRecord).map(([path, value], pIndex) => {
          const parsedValue = parsePayloadParamValue(value);
          return {
            id: `param-${index}-${pIndex}`,
            path,
            valueType: parsedValue.valueType,
            value: parsedValue.value,
          };
        })
      : [];

    return { id: `payload-rule-${index}`, models, params };
  });
}

function parsePayloadFilterRules(rules: unknown): PayloadFilterRule[] {
  if (!Array.isArray(rules)) return [];

  return rules.map((rule, index) => {
    const record = asRecord(rule) ?? {};

    const models = parsePayloadModelEntries(record.models, `filter-model-${index}`);

    const paramsRaw = record.params;
    const params = Array.isArray(paramsRaw) ? paramsRaw.map(String) : [];

    return { id: `payload-filter-rule-${index}`, models, params };
  });
}

function parseRawPayloadRules(rules: unknown): PayloadRule[] {
  if (!Array.isArray(rules)) return [];

  return rules.map((rule, index) => {
    const record = asRecord(rule) ?? {};

    const models = parsePayloadModelEntries(record.models, `raw-model-${index}`);

    const paramsRecord = asRecord(record.params);
    const params = paramsRecord
      ? Object.entries(paramsRecord).map(([path, value], pIndex) => ({
          id: `raw-param-${index}-${pIndex}`,
          path,
          valueType: 'json' as const,
          value: parseRawPayloadParamValue(value),
        }))
      : [];

    return { id: `payload-raw-rule-${index}`, models, params };
  });
}

function serializePayloadParamEntryValue(param: PayloadParamEntry): unknown {
  if (param.valueType === 'number') {
    const num = Number(param.value);
    return Number.isFinite(num) ? num : param.value;
  }
  if (param.valueType === 'boolean') {
    return param.value === 'true';
  }
  if (param.valueType === 'json') {
    try {
      return JSON.parse(param.value);
    } catch {
      return param.value;
    }
  }
  return param.value;
}

function serializePayloadHeadersForYaml(headers?: PayloadHeaderEntry[]): Record<string, string> {
  const result: Record<string, string> = {};
  for (const header of headers ?? []) {
    const name = header.name.trim();
    if (!name) continue;
    result[name] = header.value;
  }
  return result;
}

function serializePayloadConditionsForYaml(
  conditions?: PayloadParamEntry[]
): Array<Record<string, unknown>> {
  const result: Array<Record<string, unknown>> = [];
  for (const condition of conditions ?? []) {
    const path = condition.path.trim();
    if (!path) continue;
    result.push({ [path]: serializePayloadParamEntryValue(condition) });
  }
  return result;
}

function serializeStringListForYaml(items?: string[]): string[] {
  return (items ?? []).map((item) => item.trim()).filter(Boolean);
}

function serializePayloadModelsForYaml(
  models: PayloadRule['models']
): Array<Record<string, unknown>> {
  return (models || [])
    .filter((m) => m.name?.trim())
    .map((m) => {
      const obj: Record<string, unknown> = { name: m.name.trim() };
      if (m.protocol) obj.protocol = m.protocol;
      if (m.fromProtocol) obj['from-protocol'] = m.fromProtocol;

      const headers = serializePayloadHeadersForYaml(m.headers);
      if (Object.keys(headers).length) obj.headers = headers;

      const match = serializePayloadConditionsForYaml(m.match);
      if (match.length) obj.match = match;

      const notMatch = serializePayloadConditionsForYaml(m.notMatch);
      if (notMatch.length) obj['not-match'] = notMatch;

      const exist = serializeStringListForYaml(m.exist);
      if (exist.length) obj.exist = exist;

      const notExist = serializeStringListForYaml(m.notExist);
      if (notExist.length) obj['not-exist'] = notExist;

      return obj;
    });
}

function serializePayloadRulesForYaml(rules: PayloadRule[]): Array<Record<string, unknown>> {
  return rules
    .map((rule) => {
      const models = serializePayloadModelsForYaml(rule.models);

      const params: Record<string, unknown> = {};
      for (const param of rule.params || []) {
        if (!param.path?.trim()) continue;
        params[param.path.trim()] = serializePayloadParamEntryValue(param);
      }

      return { models, params };
    })
    .filter((rule) => rule.models.length > 0);
}

function serializePayloadFilterRulesForYaml(
  rules: PayloadFilterRule[]
): Array<Record<string, unknown>> {
  return rules
    .map((rule) => {
      const models = serializePayloadModelsForYaml(rule.models);

      const params = (Array.isArray(rule.params) ? rule.params : [])
        .map((path) => String(path).trim())
        .filter(Boolean);

      return { models, params };
    })
    .filter((rule) => rule.models.length > 0);
}

function serializeRawPayloadRulesForYaml(rules: PayloadRule[]): Array<Record<string, unknown>> {
  return rules
    .map((rule) => {
      const models = serializePayloadModelsForYaml(rule.models);

      const params: Record<string, unknown> = {};
      for (const param of rule.params || []) {
        if (!param.path?.trim()) continue;
        params[param.path.trim()] = param.value;
      }

      return { models, params };
    })
    .filter((rule) => rule.models.length > 0);
}

type VisualConfigState = {
  visualValues: VisualConfigValues;
  baselineValues: VisualConfigValues;
  dirtyFields: Set<string>;
  visualParseError: string | null;
};

type VisualConfigAction =
  | {
      type: 'load_success';
      values: VisualConfigValues;
    }
  | {
      type: 'load_error';
      error: string;
    }
  | {
      type: 'set_values';
      values: Partial<VisualConfigValues>;
    };

function createInitialVisualConfigState(): VisualConfigState {
  const initialValues = deepClone(DEFAULT_VISUAL_VALUES);
  return {
    visualValues: initialValues,
    baselineValues: deepClone(initialValues),
    dirtyFields: new Set(),
    visualParseError: null,
  };
}

function mergeVisualConfigValues(
  currentValues: VisualConfigValues,
  patch: Partial<VisualConfigValues>
): VisualConfigValues {
  const nextValues: VisualConfigValues = { ...currentValues, ...patch } as VisualConfigValues;
  if (patch.streaming) {
    nextValues.streaming = { ...currentValues.streaming, ...patch.streaming };
  }
  return nextValues;
}

function getNextDirtyFields(
  currentDirtyFields: Set<string>,
  patch: Partial<VisualConfigValues>,
  nextValues: VisualConfigValues,
  baselineValues: VisualConfigValues
): Set<string> {
  const nextDirtyFields = new Set(currentDirtyFields);
  const updateDirty = (key: string, isEqual: boolean) => {
    if (isEqual) {
      nextDirtyFields.delete(key);
    } else {
      nextDirtyFields.add(key);
    }
  };
  const updateScalarDirty = (key: keyof VisualConfigValues) => {
    if (Object.prototype.hasOwnProperty.call(patch, key)) {
      updateDirty(key, nextValues[key] === baselineValues[key]);
    }
  };

  (
    [
      'rmDisableAutoUpdatePanel',
      'errorLogsMaxFiles',
      'usageStatisticsEnabled',
      'redisUsageQueueRetentionSeconds',
      'passthroughHeaders',
      'disableCooling',
      'disableImageGeneration',
      'authAutoRefreshWorkers',
      'enableGeminiCliEndpoint',
      'antigravitySignatureCacheEnabled',
      'antigravitySignatureBypassStrict',
      'claudeHeaderUserAgent',
      'claudeHeaderPackageVersion',
      'claudeHeaderRuntimeVersion',
      'claudeHeaderOs',
      'claudeHeaderArch',
      'claudeHeaderTimeout',
      'claudeHeaderStabilizeDeviceProfile',
      'codexHeaderUserAgent',
      'codexHeaderBetaFeatures',
    ] as Array<keyof VisualConfigValues>
  ).forEach(updateScalarDirty);

  if (Object.prototype.hasOwnProperty.call(patch, 'host')) {
    updateDirty('host', nextValues.host === baselineValues.host);
  }
  if (Object.prototype.hasOwnProperty.call(patch, 'port')) {
    updateDirty('port', nextValues.port === baselineValues.port);
  }
  if (Object.prototype.hasOwnProperty.call(patch, 'tlsEnable')) {
    updateDirty('tlsEnable', nextValues.tlsEnable === baselineValues.tlsEnable);
  }
  if (Object.prototype.hasOwnProperty.call(patch, 'tlsCert')) {
    updateDirty('tlsCert', nextValues.tlsCert === baselineValues.tlsCert);
  }
  if (Object.prototype.hasOwnProperty.call(patch, 'tlsKey')) {
    updateDirty('tlsKey', nextValues.tlsKey === baselineValues.tlsKey);
  }
  if (Object.prototype.hasOwnProperty.call(patch, 'rmAllowRemote')) {
    updateDirty('rmAllowRemote', nextValues.rmAllowRemote === baselineValues.rmAllowRemote);
  }
  if (Object.prototype.hasOwnProperty.call(patch, 'rmSecretKey')) {
    updateDirty('rmSecretKey', nextValues.rmSecretKey === baselineValues.rmSecretKey);
  }
  if (Object.prototype.hasOwnProperty.call(patch, 'rmDisableControlPanel')) {
    updateDirty(
      'rmDisableControlPanel',
      nextValues.rmDisableControlPanel === baselineValues.rmDisableControlPanel
    );
  }
  if (Object.prototype.hasOwnProperty.call(patch, 'rmPanelRepo')) {
    updateDirty('rmPanelRepo', nextValues.rmPanelRepo === baselineValues.rmPanelRepo);
  }
  if (Object.prototype.hasOwnProperty.call(patch, 'authDir')) {
    updateDirty('authDir', nextValues.authDir === baselineValues.authDir);
  }
  if (Object.prototype.hasOwnProperty.call(patch, 'apiKeysText')) {
    updateDirty('apiKeysText', nextValues.apiKeysText === baselineValues.apiKeysText);
  }
  if (Object.prototype.hasOwnProperty.call(patch, 'debug')) {
    updateDirty('debug', nextValues.debug === baselineValues.debug);
  }
  if (Object.prototype.hasOwnProperty.call(patch, 'commercialMode')) {
    updateDirty('commercialMode', nextValues.commercialMode === baselineValues.commercialMode);
  }
  if (Object.prototype.hasOwnProperty.call(patch, 'usageStatisticsEnabled')) {
    updateDirty(
      'usageStatisticsEnabled',
      nextValues.usageStatisticsEnabled === baselineValues.usageStatisticsEnabled
    );
  }
  if (Object.prototype.hasOwnProperty.call(patch, 'loggingToFile')) {
    updateDirty('loggingToFile', nextValues.loggingToFile === baselineValues.loggingToFile);
  }
  if (Object.prototype.hasOwnProperty.call(patch, 'logsMaxTotalSizeMb')) {
    updateDirty(
      'logsMaxTotalSizeMb',
      nextValues.logsMaxTotalSizeMb === baselineValues.logsMaxTotalSizeMb
    );
  }
  if (Object.prototype.hasOwnProperty.call(patch, 'redisUsageQueueRetentionSeconds')) {
    updateDirty(
      'redisUsageQueueRetentionSeconds',
      nextValues.redisUsageQueueRetentionSeconds ===
        baselineValues.redisUsageQueueRetentionSeconds
    );
  }
  if (Object.prototype.hasOwnProperty.call(patch, 'proxyUrl')) {
    updateDirty('proxyUrl', nextValues.proxyUrl === baselineValues.proxyUrl);
  }
  if (Object.prototype.hasOwnProperty.call(patch, 'forceModelPrefix')) {
    updateDirty(
      'forceModelPrefix',
      nextValues.forceModelPrefix === baselineValues.forceModelPrefix
    );
  }
  if (Object.prototype.hasOwnProperty.call(patch, 'requestRetry')) {
    updateDirty('requestRetry', nextValues.requestRetry === baselineValues.requestRetry);
  }
  if (Object.prototype.hasOwnProperty.call(patch, 'maxRetryCredentials')) {
    updateDirty(
      'maxRetryCredentials',
      nextValues.maxRetryCredentials === baselineValues.maxRetryCredentials
    );
  }
  if (Object.prototype.hasOwnProperty.call(patch, 'maxRetryInterval')) {
    updateDirty(
      'maxRetryInterval',
      nextValues.maxRetryInterval === baselineValues.maxRetryInterval
    );
  }
  if (Object.prototype.hasOwnProperty.call(patch, 'wsAuth')) {
    updateDirty('wsAuth', nextValues.wsAuth === baselineValues.wsAuth);
  }
  if (Object.prototype.hasOwnProperty.call(patch, 'quotaSwitchProject')) {
    updateDirty(
      'quotaSwitchProject',
      nextValues.quotaSwitchProject === baselineValues.quotaSwitchProject
    );
  }
  if (Object.prototype.hasOwnProperty.call(patch, 'quotaSwitchPreviewModel')) {
    updateDirty(
      'quotaSwitchPreviewModel',
      nextValues.quotaSwitchPreviewModel === baselineValues.quotaSwitchPreviewModel
    );
  }
  if (Object.prototype.hasOwnProperty.call(patch, 'quotaAntigravityCredits')) {
    updateDirty(
      'quotaAntigravityCredits',
      nextValues.quotaAntigravityCredits === baselineValues.quotaAntigravityCredits
    );
  }
  if (Object.prototype.hasOwnProperty.call(patch, 'routingStrategy')) {
    updateDirty('routingStrategy', nextValues.routingStrategy === baselineValues.routingStrategy);
  }
  if (Object.prototype.hasOwnProperty.call(patch, 'routingSessionAffinity')) {
    updateDirty(
      'routingSessionAffinity',
      nextValues.routingSessionAffinity === baselineValues.routingSessionAffinity
    );
  }
  if (Object.prototype.hasOwnProperty.call(patch, 'routingSessionAffinityTTL')) {
    updateDirty(
      'routingSessionAffinityTTL',
      nextValues.routingSessionAffinityTTL === baselineValues.routingSessionAffinityTTL
    );
  }
  if (Object.prototype.hasOwnProperty.call(patch, 'payloadDefaultRules')) {
    updateDirty(
      'payloadDefaultRules',
      arePayloadRulesEqual(nextValues.payloadDefaultRules, baselineValues.payloadDefaultRules)
    );
  }
  if (Object.prototype.hasOwnProperty.call(patch, 'payloadDefaultRawRules')) {
    updateDirty(
      'payloadDefaultRawRules',
      arePayloadRulesEqual(nextValues.payloadDefaultRawRules, baselineValues.payloadDefaultRawRules)
    );
  }
  if (Object.prototype.hasOwnProperty.call(patch, 'payloadOverrideRules')) {
    updateDirty(
      'payloadOverrideRules',
      arePayloadRulesEqual(nextValues.payloadOverrideRules, baselineValues.payloadOverrideRules)
    );
  }
  if (Object.prototype.hasOwnProperty.call(patch, 'payloadOverrideRawRules')) {
    updateDirty(
      'payloadOverrideRawRules',
      arePayloadRulesEqual(
        nextValues.payloadOverrideRawRules,
        baselineValues.payloadOverrideRawRules
      )
    );
  }
  if (Object.prototype.hasOwnProperty.call(patch, 'payloadFilterRules')) {
    updateDirty(
      'payloadFilterRules',
      arePayloadFilterRulesEqual(nextValues.payloadFilterRules, baselineValues.payloadFilterRules)
    );
  }
  if (patch.streaming) {
    const streamingPatch = patch.streaming;
    if (Object.prototype.hasOwnProperty.call(streamingPatch, 'keepaliveSeconds')) {
      updateDirty(
        'streaming.keepaliveSeconds',
        nextValues.streaming.keepaliveSeconds === baselineValues.streaming.keepaliveSeconds
      );
    }
    if (Object.prototype.hasOwnProperty.call(streamingPatch, 'bootstrapRetries')) {
      updateDirty(
        'streaming.bootstrapRetries',
        nextValues.streaming.bootstrapRetries === baselineValues.streaming.bootstrapRetries
      );
    }
    if (Object.prototype.hasOwnProperty.call(streamingPatch, 'nonstreamKeepaliveInterval')) {
      updateDirty(
        'streaming.nonstreamKeepaliveInterval',
        nextValues.streaming.nonstreamKeepaliveInterval ===
          baselineValues.streaming.nonstreamKeepaliveInterval
      );
    }
  }

  return nextDirtyFields;
}

function visualConfigReducer(
  state: VisualConfigState,
  action: VisualConfigAction
): VisualConfigState {
  switch (action.type) {
    case 'load_success':
      return {
        visualValues: action.values,
        baselineValues: deepClone(action.values),
        dirtyFields: new Set(),
        visualParseError: null,
      };
    case 'load_error':
      return {
        ...state,
        visualParseError: action.error,
      };
    case 'set_values': {
      const nextValues = mergeVisualConfigValues(state.visualValues, action.values);
      const nextDirtyFields = getNextDirtyFields(
        state.dirtyFields,
        action.values,
        nextValues,
        state.baselineValues
      );

      return {
        ...state,
        visualValues: nextValues,
        dirtyFields: nextDirtyFields,
      };
    }
    default:
      return state;
  }
}

export function useVisualConfig() {
  const [state, dispatch] = useReducer(
    visualConfigReducer,
    undefined,
    createInitialVisualConfigState
  );
  const { visualValues, visualParseError, dirtyFields } = state;
  const visualDirty = dirtyFields.size > 0;
  const visualValidationErrors = useMemo(
    () => getVisualConfigValidationErrors(visualValues),
    [visualValues]
  );
  const visualHasPayloadValidationErrors = useMemo(
    () =>
      hasPayloadParamValidationErrors(visualValues.payloadDefaultRules) ||
      hasPayloadParamValidationErrors(visualValues.payloadDefaultRawRules) ||
      hasPayloadParamValidationErrors(visualValues.payloadOverrideRules) ||
      hasPayloadParamValidationErrors(visualValues.payloadOverrideRawRules),
    [
      visualValues.payloadDefaultRules,
      visualValues.payloadDefaultRawRules,
      visualValues.payloadOverrideRules,
      visualValues.payloadOverrideRawRules,
    ]
  );

  const loadVisualValuesFromYaml = useCallback((yamlContent: string) => {
    try {
      const document = parseDocument(yamlContent);
      if (document.errors.length > 0) {
        throw new Error(document.errors[0]?.message ?? 'Invalid YAML');
      }

      const parsedRaw: unknown = parseYaml(yamlContent) || {};
      const parsed = asRecord(parsedRaw) ?? {};
      const tls = readConfigRecord(parsed, CONFIG_PATHS.tls);
      const remoteManagement = readConfigRecord(parsed, CONFIG_PATHS.management);
      const quotaExceeded = asRecord(readAtPath(parsed, ['quota-exceeded']).value);
      const routing = asRecord(parsed.routing);
      const payload = readConfigRecord(parsed, CONFIG_PATHS.payload);
      const streaming = readConfigRecord(parsed, CONFIG_PATHS.streaming);
      const claudeHeaderDefaults = readConfigRecord(parsed, CONFIG_PATHS.claudeHeaderDefaults);
      const codexHeaderDefaults = readConfigRecord(parsed, CONFIG_PATHS.codexHeaderDefaults);

      const newValues: VisualConfigValues = {
        host: readConfigString(parsed, CONFIG_PATHS.host),
        port: readConfigString(parsed, CONFIG_PATHS.port),

        tlsEnable: Boolean(tls?.enable),
        tlsCert: typeof tls?.cert === 'string' ? tls.cert : '',
        tlsKey: typeof tls?.key === 'string' ? tls.key : '',

        rmAllowRemote: Boolean(remoteManagement?.['allow-remote']),
        rmSecretKey:
          typeof remoteManagement?.['secret-key'] === 'string'
            ? remoteManagement['secret-key']
            : '',
        rmDisableControlPanel: Boolean(remoteManagement?.['disable-control-panel']),
        rmDisableAutoUpdatePanel: Boolean(remoteManagement?.['disable-auto-update-panel']),
        rmPanelRepo:
          typeof remoteManagement?.['panel-github-repository'] === 'string'
            ? remoteManagement['panel-github-repository']
            : typeof remoteManagement?.['panel-repo'] === 'string'
              ? remoteManagement['panel-repo']
              : '',

        authDir: readConfigString(parsed, CONFIG_PATHS.authDir),
        apiKeysText: resolveApiKeysText(parsed),

        debug: readConfigBoolean(parsed, CONFIG_PATHS.debug),
        commercialMode: readConfigBoolean(parsed, CONFIG_PATHS.commercialMode),
        usageStatisticsEnabled: readConfigBoolean(parsed, CONFIG_PATHS.usageStatisticsEnabled),
        loggingToFile: readConfigBoolean(parsed, CONFIG_PATHS.loggingToFile),
        logsMaxTotalSizeMb: readConfigString(parsed, CONFIG_PATHS.logsMaxTotalSizeMb),
        errorLogsMaxFiles: readConfigString(parsed, CONFIG_PATHS.errorLogsMaxFiles),
        redisUsageQueueRetentionSeconds: readConfigString(
          parsed,
          CONFIG_PATHS.redisUsageQueueRetentionSeconds
        ),

        proxyUrl: readConfigString(parsed, CONFIG_PATHS.proxyUrl),
        forceModelPrefix: readConfigBoolean(parsed, CONFIG_PATHS.forceModelPrefix),
        passthroughHeaders: readConfigBoolean(parsed, CONFIG_PATHS.passthroughHeaders),
        requestRetry: readConfigString(parsed, CONFIG_PATHS.requestRetry),
        maxRetryCredentials: readConfigString(parsed, CONFIG_PATHS.maxRetryCredentials),
        maxRetryInterval: readConfigString(parsed, CONFIG_PATHS.maxRetryInterval),
        disableCooling: readConfigBoolean(parsed, CONFIG_PATHS.disableCooling),
        disableImageGeneration: parseDisableImageGenerationMode(
          readConfigValue(parsed, CONFIG_PATHS.disableImageGeneration).value
        ),
        authAutoRefreshWorkers: readConfigString(parsed, CONFIG_PATHS.authAutoRefreshWorkers),
        wsAuth: readConfigBoolean(parsed, CONFIG_PATHS.wsAuth),
        enableGeminiCliEndpoint: Boolean(
          readAtPath(parsed, GEMINI_CLI_ENDPOINT_PATH).value ?? false
        ),
        antigravitySignatureCacheEnabled: readConfigBoolean(
          parsed,
          CONFIG_PATHS.antigravitySignatureCacheEnabled,
          true
        ),
        antigravitySignatureBypassStrict: readConfigBoolean(
          parsed,
          CONFIG_PATHS.antigravitySignatureBypassStrict
        ),

        claudeHeaderUserAgent: readNestedString(claudeHeaderDefaults, ['user-agent']),
        claudeHeaderPackageVersion: readNestedString(claudeHeaderDefaults, ['package-version']),
        claudeHeaderRuntimeVersion: readNestedString(claudeHeaderDefaults, ['runtime-version']),
        claudeHeaderOs: readNestedString(claudeHeaderDefaults, ['os']),
        claudeHeaderArch: readNestedString(claudeHeaderDefaults, ['arch']),
        claudeHeaderTimeout: readNestedString(claudeHeaderDefaults, ['timeout']),
        claudeHeaderStabilizeDeviceProfile: readNestedBoolean(claudeHeaderDefaults, [
          'stabilize-device-profile'
        ]),
        codexHeaderUserAgent: readNestedString(codexHeaderDefaults, ['user-agent']),
        codexHeaderBetaFeatures: readNestedString(codexHeaderDefaults, ['beta-features']),

        quotaSwitchProject: Boolean(quotaExceeded?.['switch-project'] ?? true),
        quotaSwitchPreviewModel: Boolean(quotaExceeded?.['switch-preview-model'] ?? true),
        quotaAntigravityCredits: readConfigBoolean(parsed, CONFIG_PATHS.antigravityCredits),

        routingStrategy: routing?.strategy === 'fill-first' ? 'fill-first' : 'round-robin',
        routingSessionAffinity: Boolean(
          routing?.['session-affinity'] ?? routing?.sessionAffinity ?? routing?.['sessionAffinity']
        ),
        routingSessionAffinityTTL:
          typeof routing?.['session-affinity-ttl'] === 'string'
            ? routing['session-affinity-ttl']
            : typeof routing?.sessionAffinityTTL === 'string'
              ? routing.sessionAffinityTTL
              : typeof routing?.['sessionAffinityTTL'] === 'string'
                ? routing['sessionAffinityTTL']
                : '',

        payloadDefaultRules: parsePayloadRules(payload?.default),
        payloadDefaultRawRules: parseRawPayloadRules(payload?.['default-raw']),
        payloadOverrideRules: parsePayloadRules(payload?.override),
        payloadOverrideRawRules: parseRawPayloadRules(payload?.['override-raw']),
        payloadFilterRules: parsePayloadFilterRules(payload?.filter),

        streaming: {
          keepaliveSeconds: String(streaming?.['keepalive-seconds'] ?? ''),
          bootstrapRetries: String(streaming?.['bootstrap-retries'] ?? ''),
          nonstreamKeepaliveInterval: readConfigString(
            parsed,
            CONFIG_PATHS.nonstreamKeepaliveInterval
          ),
        },
      };

      dispatch({ type: 'load_success', values: newValues });
      return { ok: true as const };
    } catch (error: unknown) {
      const message = error instanceof Error ? error.message : 'Invalid YAML';
      dispatch({ type: 'load_error', error: message });
      return { ok: false as const, error: message };
    }
  }, []);

  const applyVisualChangesToYaml = useCallback(
    (currentYaml: string): string => {
      try {
        const doc = parseDocument(currentYaml);
        if (doc.errors.length > 0) return currentYaml;
        if (!isMap(doc.contents)) {
          doc.contents = doc.createNode({}) as unknown as typeof doc.contents;
        }
        const values = visualValues;
        const preferV8 = isV8ConfigDocument(doc);
        const pathOf = (pair: ConfigPathPair): YamlPath =>
          resolveDocPath(doc, pair, preferV8);

        const hostPath = pathOf(CONFIG_PATHS.host);
        setStringInDoc(doc, hostPath, values.host);
        setIntFromStringInDoc(doc, pathOf(CONFIG_PATHS.port), values.port);

        const tlsPath = pathOf(CONFIG_PATHS.tls);
        if (
          docHas(doc, tlsPath) ||
          values.tlsEnable ||
          values.tlsCert.trim() ||
          values.tlsKey.trim()
        ) {
          ensureMapInDoc(doc, tlsPath);
          setBooleanInDoc(doc, [...tlsPath, 'enable'], values.tlsEnable);
          setStringInDoc(doc, [...tlsPath, 'cert'], values.tlsCert);
          setStringInDoc(doc, [...tlsPath, 'key'], values.tlsKey);
          deleteIfMapEmpty(doc, tlsPath);
        }

        const managementPath = pathOf(CONFIG_PATHS.management);
        if (
          docHas(doc, managementPath) ||
          values.rmAllowRemote ||
          values.rmSecretKey.trim() ||
          values.rmDisableControlPanel ||
          values.rmDisableAutoUpdatePanel ||
          values.rmPanelRepo.trim()
        ) {
          ensureMapInDoc(doc, managementPath);
          setBooleanInDoc(doc, [...managementPath, 'allow-remote'], values.rmAllowRemote);
          setStringInDoc(doc, [...managementPath, 'secret-key'], values.rmSecretKey);
          setBooleanInDoc(
            doc,
            [...managementPath, 'disable-control-panel'],
            values.rmDisableControlPanel
          );
          setBooleanInDoc(
            doc,
            [...managementPath, 'disable-auto-update-panel'],
            values.rmDisableAutoUpdatePanel
          );
          setStringInDoc(doc, [...managementPath, 'panel-github-repository'], values.rmPanelRepo);
          if (docHas(doc, [...managementPath, 'panel-repo'])) {
            doc.deleteIn([...managementPath, 'panel-repo']);
          }
          deleteIfMapEmpty(doc, managementPath);
        }

        setStringInDoc(doc, pathOf(CONFIG_PATHS.authDir), values.authDir);

        // A root-level `api-keys` mapping holds grouped provider credentials
        // (api-keys.codex[...], ...), not client keys, so never write client keys there.
        const rootApiKeys = doc.getIn(CONFIG_PATHS.apiKeys.legacy, true);
        const rootApiKeysIsCredentials = isMap(rootApiKeys);
        const apiKeysPath = docHas(doc, CONFIG_PATHS.apiKeys.v8)
          ? CONFIG_PATHS.apiKeys.v8
          : docHas(doc, CONFIG_PATHS.apiKeys.legacy) && !rootApiKeysIsCredentials
            ? CONFIG_PATHS.apiKeys.legacy
            : preferV8
              ? CONFIG_PATHS.apiKeys.v8
              : CONFIG_PATHS.apiKeys.legacy;
        // Only touch the key list when the field changed, so unrelated saves preserve
        // its comments and formatting.
        if (dirtyFields.has('apiKeysText')) {
          const apiKeys = values.apiKeysText
            .split('\n')
            .map((key) => key.trim())
            .filter(Boolean);
          if (apiKeys.length > 0) {
            doc.setIn(apiKeysPath, apiKeys);
          } else if (docHas(doc, apiKeysPath)) {
            doc.deleteIn(apiKeysPath);
          }
          deleteEmptyAncestors(doc, apiKeysPath);
        }
        deleteLegacyApiKeysProvider(doc);

        setBooleanInDoc(doc, pathOf(CONFIG_PATHS.debug), values.debug);

        setBooleanInDoc(doc, pathOf(CONFIG_PATHS.commercialMode), values.commercialMode);
        setBooleanInDoc(
          doc,
          pathOf(CONFIG_PATHS.usageStatisticsEnabled),
          values.usageStatisticsEnabled
        );
        setBooleanInDoc(doc, pathOf(CONFIG_PATHS.loggingToFile), values.loggingToFile);
        setIntFromStringInDoc(
          doc,
          pathOf(CONFIG_PATHS.logsMaxTotalSizeMb),
          values.logsMaxTotalSizeMb
        );
        setIntFromStringInDoc(doc, pathOf(CONFIG_PATHS.errorLogsMaxFiles), values.errorLogsMaxFiles);
        const redisRetentionPath = pathOf(CONFIG_PATHS.redisUsageQueueRetentionSeconds);
        if (
          shouldWriteManagedField(
            doc,
            redisRetentionPath,
            dirtyFields,
            'redisUsageQueueRetentionSeconds'
          )
        ) {
          setIntFromStringInDoc(
            doc,
            redisRetentionPath,
            values.redisUsageQueueRetentionSeconds
          );
        }

        setStringInDoc(doc, pathOf(CONFIG_PATHS.proxyUrl), values.proxyUrl);
        setBooleanInDoc(doc, pathOf(CONFIG_PATHS.forceModelPrefix), values.forceModelPrefix);
        setBooleanInDoc(doc, pathOf(CONFIG_PATHS.passthroughHeaders), values.passthroughHeaders);
        setIntFromStringInDoc(doc, pathOf(CONFIG_PATHS.requestRetry), values.requestRetry);
        setIntFromStringInDoc(
          doc,
          pathOf(CONFIG_PATHS.maxRetryCredentials),
          values.maxRetryCredentials
        );
        setIntFromStringInDoc(doc, pathOf(CONFIG_PATHS.maxRetryInterval), values.maxRetryInterval);
        setBooleanInDoc(doc, pathOf(CONFIG_PATHS.disableCooling), values.disableCooling);
        setDisableImageGenerationInDoc(
          doc,
          pathOf(CONFIG_PATHS.disableImageGeneration),
          values.disableImageGeneration
        );
        setIntFromStringInDoc(
          doc,
          pathOf(CONFIG_PATHS.authAutoRefreshWorkers),
          values.authAutoRefreshWorkers
        );
        setBooleanInDoc(doc, pathOf(CONFIG_PATHS.wsAuth), values.wsAuth);
        // The Gemini CLI internal endpoint toggle has no v8 destination anymore.
        // Preserve a legacy key when present, never materialize one in a v8 file.
        if (docHas(doc, GEMINI_CLI_ENDPOINT_PATH)) {
          setBooleanInDoc(doc, GEMINI_CLI_ENDPOINT_PATH, values.enableGeminiCliEndpoint);
        }
        const signatureCachePath = pathOf(CONFIG_PATHS.antigravitySignatureCacheEnabled);
        if (docHas(doc, signatureCachePath) || !values.antigravitySignatureCacheEnabled) {
          doc.setIn(signatureCachePath, values.antigravitySignatureCacheEnabled);
        }
        setBooleanInDoc(
          doc,
          pathOf(CONFIG_PATHS.antigravitySignatureBypassStrict),
          values.antigravitySignatureBypassStrict
        );

        const claudeHeaderPath = pathOf(CONFIG_PATHS.claudeHeaderDefaults);
        if (
          docHas(doc, claudeHeaderPath) ||
          values.claudeHeaderUserAgent.trim() ||
          values.claudeHeaderPackageVersion.trim() ||
          values.claudeHeaderRuntimeVersion.trim() ||
          values.claudeHeaderOs.trim() ||
          values.claudeHeaderArch.trim() ||
          values.claudeHeaderTimeout.trim() ||
          values.claudeHeaderStabilizeDeviceProfile
        ) {
          ensureMapInDoc(doc, claudeHeaderPath);
          setStringInDoc(
            doc,
            [...claudeHeaderPath, 'user-agent'],
            values.claudeHeaderUserAgent
          );
          setStringInDoc(
            doc,
            [...claudeHeaderPath, 'package-version'],
            values.claudeHeaderPackageVersion
          );
          setStringInDoc(
            doc,
            [...claudeHeaderPath, 'runtime-version'],
            values.claudeHeaderRuntimeVersion
          );
          setStringInDoc(doc, [...claudeHeaderPath, 'os'], values.claudeHeaderOs);
          setStringInDoc(doc, [...claudeHeaderPath, 'arch'], values.claudeHeaderArch);
          setStringInDoc(doc, [...claudeHeaderPath, 'timeout'], values.claudeHeaderTimeout);
          setBooleanInDoc(
            doc,
            [...claudeHeaderPath, 'stabilize-device-profile'],
            values.claudeHeaderStabilizeDeviceProfile
          );
          deleteIfMapEmpty(doc, claudeHeaderPath);
        }

        const codexHeaderPath = pathOf(CONFIG_PATHS.codexHeaderDefaults);
        if (
          docHas(doc, codexHeaderPath) ||
          values.codexHeaderUserAgent.trim() ||
          values.codexHeaderBetaFeatures.trim()
        ) {
          ensureMapInDoc(doc, codexHeaderPath);
          setStringInDoc(
            doc,
            [...codexHeaderPath, 'user-agent'],
            values.codexHeaderUserAgent
          );
          setStringInDoc(
            doc,
            [...codexHeaderPath, 'beta-features'],
            values.codexHeaderBetaFeatures
          );
          deleteIfMapEmpty(doc, codexHeaderPath);
        }

        // `quota-exceeded` stays a shared root in v8; only antigravity-credits moved
        // to oauth.providers.antigravity.antigravity-credits.
        const antigravityCreditsPath = pathOf(CONFIG_PATHS.antigravityCredits);
        const writeAntigravityCredits = shouldWriteManagedField(
          doc,
          antigravityCreditsPath,
          dirtyFields,
          'quotaAntigravityCredits'
        );
        if (
          docHas(doc, ['quota-exceeded']) ||
          !values.quotaSwitchProject ||
          !values.quotaSwitchPreviewModel ||
          writeAntigravityCredits
        ) {
          ensureMapInDoc(doc, ['quota-exceeded']);
          doc.setIn(['quota-exceeded', 'switch-project'], values.quotaSwitchProject);
          doc.setIn(['quota-exceeded', 'switch-preview-model'], values.quotaSwitchPreviewModel);
          deleteIfMapEmpty(doc, ['quota-exceeded']);
        }
        if (writeAntigravityCredits) {
          doc.setIn(antigravityCreditsPath, values.quotaAntigravityCredits);
        }

        if (
          docHas(doc, ['routing']) ||
          values.routingStrategy !== 'round-robin' ||
          values.routingSessionAffinity ||
          values.routingSessionAffinityTTL.trim()
        ) {
          ensureMapInDoc(doc, ['routing']);
          doc.setIn(['routing', 'strategy'], values.routingStrategy);
          setBooleanInDoc(doc, ['routing', 'session-affinity'], values.routingSessionAffinity);
          setStringInDoc(
            doc,
            ['routing', 'session-affinity-ttl'],
            values.routingSessionAffinityTTL
          );
          deleteIfMapEmpty(doc, ['routing']);
        }

        const keepaliveSeconds =
          typeof values.streaming?.keepaliveSeconds === 'string'
            ? values.streaming.keepaliveSeconds
            : '';
        const bootstrapRetries =
          typeof values.streaming?.bootstrapRetries === 'string'
            ? values.streaming.bootstrapRetries
            : '';
        const nonstreamKeepaliveInterval =
          typeof values.streaming?.nonstreamKeepaliveInterval === 'string'
            ? values.streaming.nonstreamKeepaliveInterval
            : '';

        const streamingPath = pathOf(CONFIG_PATHS.streaming);
        const streamingDefined =
          docHas(doc, streamingPath) || keepaliveSeconds.trim() || bootstrapRetries.trim();
        if (streamingDefined) {
          ensureMapInDoc(doc, streamingPath);
          setIntFromStringInDoc(doc, [...streamingPath, 'keepalive-seconds'], keepaliveSeconds);
          setIntFromStringInDoc(doc, [...streamingPath, 'bootstrap-retries'], bootstrapRetries);
          deleteIfMapEmpty(doc, streamingPath);
        }

        setIntFromStringInDoc(
          doc,
          pathOf(CONFIG_PATHS.nonstreamKeepaliveInterval),
          nonstreamKeepaliveInterval
        );

        const payloadPath = pathOf(CONFIG_PATHS.payload);
        if (
          docHas(doc, payloadPath) ||
          values.payloadDefaultRules.length > 0 ||
          values.payloadDefaultRawRules.length > 0 ||
          values.payloadOverrideRules.length > 0 ||
          values.payloadOverrideRawRules.length > 0 ||
          values.payloadFilterRules.length > 0
        ) {
          ensureMapInDoc(doc, payloadPath);
          if (values.payloadDefaultRules.length > 0) {
            doc.setIn(
              [...payloadPath, 'default'],
              serializePayloadRulesForYaml(values.payloadDefaultRules)
            );
          } else if (docHas(doc, [...payloadPath, 'default'])) {
            doc.deleteIn([...payloadPath, 'default']);
          }
          if (values.payloadDefaultRawRules.length > 0) {
            doc.setIn(
              [...payloadPath, 'default-raw'],
              serializeRawPayloadRulesForYaml(values.payloadDefaultRawRules)
            );
          } else if (docHas(doc, [...payloadPath, 'default-raw'])) {
            doc.deleteIn([...payloadPath, 'default-raw']);
          }
          if (values.payloadOverrideRules.length > 0) {
            doc.setIn(
              [...payloadPath, 'override'],
              serializePayloadRulesForYaml(values.payloadOverrideRules)
            );
          } else if (docHas(doc, [...payloadPath, 'override'])) {
            doc.deleteIn([...payloadPath, 'override']);
          }
          if (values.payloadOverrideRawRules.length > 0) {
            doc.setIn(
              [...payloadPath, 'override-raw'],
              serializeRawPayloadRulesForYaml(values.payloadOverrideRawRules)
            );
          } else if (docHas(doc, [...payloadPath, 'override-raw'])) {
            doc.deleteIn([...payloadPath, 'override-raw']);
          }
          if (values.payloadFilterRules.length > 0) {
            doc.setIn(
              [...payloadPath, 'filter'],
              serializePayloadFilterRulesForYaml(values.payloadFilterRules)
            );
          } else if (docHas(doc, [...payloadPath, 'filter'])) {
            doc.deleteIn([...payloadPath, 'filter']);
          }
          deleteIfMapEmpty(doc, payloadPath);
        }

        return doc.toString({ indent: 2, lineWidth: 120, minContentWidth: 0 });
      } catch {
        return currentYaml;
      }
    },
    [dirtyFields, visualValues]
  );

  const setVisualValues = useCallback((newValues: Partial<VisualConfigValues>) => {
    dispatch({ type: 'set_values', values: newValues });
  }, []);

  return {
    visualValues,
    visualDirty,
    visualParseError,
    visualValidationErrors,
    visualHasPayloadValidationErrors,
    loadVisualValuesFromYaml,
    applyVisualChangesToYaml,
    setVisualValues,
  };
}

export const VISUAL_CONFIG_PROTOCOL_OPTIONS = [
  {
    value: '',
    labelKey: 'config_management.visual.payload_rules.provider_default',
    defaultLabel: 'Default',
  },
  {
    value: 'openai',
    labelKey: 'config_management.visual.payload_rules.provider_openai',
    defaultLabel: 'OpenAI',
  },
  {
    value: 'openai-response',
    labelKey: 'config_management.visual.payload_rules.provider_openai_response',
    defaultLabel: 'OpenAI Response',
  },
  {
    value: 'gemini',
    labelKey: 'config_management.visual.payload_rules.provider_gemini',
    defaultLabel: 'Gemini',
  },
  {
    value: 'claude',
    labelKey: 'config_management.visual.payload_rules.provider_claude',
    defaultLabel: 'Claude',
  },
  {
    value: 'codex',
    labelKey: 'config_management.visual.payload_rules.provider_codex',
    defaultLabel: 'Codex',
  },
  {
    value: 'antigravity',
    labelKey: 'config_management.visual.payload_rules.provider_antigravity',
    defaultLabel: 'Antigravity',
  },
] as const;

export const VISUAL_CONFIG_PAYLOAD_VALUE_TYPE_OPTIONS = [
  {
    value: 'string',
    labelKey: 'config_management.visual.payload_rules.value_type_string',
    defaultLabel: 'String',
  },
  {
    value: 'number',
    labelKey: 'config_management.visual.payload_rules.value_type_number',
    defaultLabel: 'Number',
  },
  {
    value: 'boolean',
    labelKey: 'config_management.visual.payload_rules.value_type_boolean',
    defaultLabel: 'Boolean',
  },
  {
    value: 'json',
    labelKey: 'config_management.visual.payload_rules.value_type_json',
    defaultLabel: 'JSON',
  },
] as const satisfies ReadonlyArray<{
  value: PayloadParamValueType;
  labelKey: string;
  defaultLabel: string;
}>;
