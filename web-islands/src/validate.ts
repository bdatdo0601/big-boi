export type JsonPrimitive = string | number | boolean | null;

export type JsonValue = JsonPrimitive | readonly JsonValue[] | JsonRecord;

export interface JsonRecord {
  readonly [key: string]: JsonValue;
}

export type OptionalField<T> =
  | { readonly ok: true; readonly value: T | undefined }
  | { readonly ok: false };

export type DefaultedField<T> = { readonly ok: true; readonly value: T } | { readonly ok: false };

export function isUnknownString(value: unknown): value is string {
  return Object.prototype.toString.call(value) === "[object String]" && Object(value) !== value;
}

export function isUnknownJsonArray(value: unknown): value is readonly JsonValue[] {
  return Array.isArray(value);
}

export function isUnknownJsonRecord(value: unknown): value is JsonRecord {
  return (
    value !== null &&
    Object(value) === value &&
    !Array.isArray(value) &&
    Object.prototype.toString.call(value) === "[object Object]"
  );
}

export function isString(value: JsonValue | undefined): value is string {
  return Object.prototype.toString.call(value) === "[object String]" && Object(value) !== value;
}

export function isNumber(value: JsonValue | undefined): value is number {
  return (
    Object.prototype.toString.call(value) === "[object Number]" &&
    Object(value) !== value &&
    Number.isFinite(value)
  );
}

export function isBoolean(value: JsonValue | undefined): value is boolean {
  return value === true || value === false;
}

export function isJsonArray(value: JsonValue | undefined): value is readonly JsonValue[] {
  return Array.isArray(value);
}

export function isJsonRecord(value: JsonValue | undefined): value is JsonRecord {
  return (
    value !== undefined &&
    value !== null &&
    Object(value) === value &&
    !Array.isArray(value) &&
    Object.prototype.toString.call(value) === "[object Object]"
  );
}

export function getOwnField(record: JsonRecord, key: string): JsonValue | undefined {
  if (!Object.prototype.hasOwnProperty.call(record, key)) {
    return undefined;
  }

  return record[key];
}

export function readRequiredString(record: JsonRecord, key: string): string | null {
  const raw = getOwnField(record, key);

  return isString(raw) ? raw : null;
}

export function readNonEmptyString(record: JsonRecord, key: string): string | null {
  const raw = getOwnField(record, key);

  return isString(raw) && raw.length > 0 ? raw : null;
}

export function readOptionalString(record: JsonRecord, key: string): OptionalField<string> {
  const raw = getOwnField(record, key);

  if (raw === undefined) {
    return { ok: true, value: undefined };
  }

  return isString(raw) ? { ok: true, value: raw } : { ok: false };
}

export function readStringWithDefault(
  record: JsonRecord,
  key: string,
  fallback: string,
): DefaultedField<string> {
  const raw = getOwnField(record, key);

  if (raw === undefined) {
    return { ok: true, value: fallback };
  }

  return isString(raw) ? { ok: true, value: raw } : { ok: false };
}

export function readOptionalNumber(record: JsonRecord, key: string): OptionalField<number> {
  const raw = getOwnField(record, key);

  if (raw === undefined) {
    return { ok: true, value: undefined };
  }

  return isNumber(raw) ? { ok: true, value: raw } : { ok: false };
}

export function readNumberWithDefault(
  record: JsonRecord,
  key: string,
  fallback: number,
): DefaultedField<number> {
  const raw = getOwnField(record, key);

  if (raw === undefined) {
    return { ok: true, value: fallback };
  }

  return isNumber(raw) ? { ok: true, value: raw } : { ok: false };
}

export function readRequiredBoolean(record: JsonRecord, key: string): boolean | null {
  const raw = getOwnField(record, key);

  return isBoolean(raw) ? raw : null;
}

export function readOptionalBoolean(record: JsonRecord, key: string): OptionalField<boolean> {
  const raw = getOwnField(record, key);

  if (raw === undefined) {
    return { ok: true, value: undefined };
  }

  return isBoolean(raw) ? { ok: true, value: raw } : { ok: false };
}

export function readStringArray(value: JsonValue): string[] | null {
  if (!isJsonArray(value)) {
    return null;
  }

  const out: string[] = [];

  for (const item of value) {
    if (!isString(item)) {
      return null;
    }

    out.push(item);
  }

  return out;
}

export function readOptionalStringArray(record: JsonRecord, key: string): OptionalField<string[]> {
  const raw = getOwnField(record, key);

  if (raw === undefined) {
    return { ok: true, value: undefined };
  }

  const arr = readStringArray(raw);

  return arr === null ? { ok: false } : { ok: true, value: arr };
}

export function readStringArrayWithDefault(
  record: JsonRecord,
  key: string,
): DefaultedField<string[]> {
  const raw = getOwnField(record, key);

  if (raw === undefined) {
    return { ok: true, value: [] };
  }

  const arr = readStringArray(raw);

  return arr === null ? { ok: false } : { ok: true, value: arr };
}
