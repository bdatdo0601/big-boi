import { execFile } from "node:child_process";
import * as fs from "node:fs/promises";
import * as os from "node:os";
import * as path from "node:path";
import { promisify } from "node:util";
import { z } from "zod";

const execFileAsync = promisify(execFile);

const OP_PREFIX = "op://";
const OP_OPTIONAL_PREFIX = "op-optional://";

const ErrnoSchema = z.object({
  code: z.string(),
});

export interface OpSecretRunner {
  readSecret(opRef: string, serviceAccountToken?: string): Promise<string>;
}

export interface LoadRuntimeEnvOptions {
  readonly configFilePath?: string | undefined;
  readonly baseEnv?: Readonly<Record<string, string | undefined>> | undefined;
  readonly homeDir?: string | undefined;
  readonly opRunner?: OpSecretRunner | undefined;
}

export interface LoadedRuntimeEnv {
  readonly values: ReadonlyMap<string, string>;
  readonly configFileLoaded: string | null;
  readonly resolvedOpRefs: readonly string[];
  readonly skippedOptionalOpRefs: readonly string[];
  readonly opTokenSource: "env" | "file" | "none";
}

export function createCliOpSecretRunner(opBin: string = "op"): OpSecretRunner {
  return {
    async readSecret(opRef: string, serviceAccountToken?: string): Promise<string> {
      const childEnv: NodeJS.ProcessEnv = { ...process.env };

      if (serviceAccountToken !== undefined && serviceAccountToken.length > 0) {
        childEnv["OP_SERVICE_ACCOUNT_TOKEN"] = serviceAccountToken;
      }

      try {
        const result = await execFileAsync(opBin, ["read", "--no-newline", opRef], {
          env: childEnv,
        });

        return result.stdout.replace(/\r?\n$/, "");
      } catch (error) {
        const message = error instanceof Error ? error.message : String(error);

        const sanitized =
          serviceAccountToken !== undefined && serviceAccountToken.length > 0
            ? message.split(serviceAccountToken).join("[REDACTED]")
            : message;

        throw new Error(`1Password CLI failed reading ${opRef}: ${sanitized}`, { cause: error });
      }
    },
  };
}

function stripMatchingQuotes(raw: string): string {
  if (raw.length < 2) {
    return raw;
  }

  const first = raw[0];
  const last = raw[raw.length - 1];

  if ((first === '"' && last === '"') || (first === "'" && last === "'")) {
    return raw.slice(1, -1);
  }

  return raw;
}

export function parseEnvFile(content: string): Map<string, string> {
  const entries = new Map<string, string>();
  const lines = content.split(/\r?\n/);

  for (const rawLine of lines) {
    const trimmed = rawLine.trim();

    if (trimmed.length === 0 || trimmed.startsWith("#")) {
      continue;
    }

    const withoutExport = trimmed.startsWith("export ") ? trimmed.slice(7).trim() : trimmed;
    const eqIdx = withoutExport.indexOf("=");

    if (eqIdx <= 0) {
      continue;
    }

    const key = withoutExport.slice(0, eqIdx).trim();

    if (key.length === 0) {
      continue;
    }

    const rawVal = withoutExport.slice(eqIdx + 1).trim();
    entries.set(key, stripMatchingQuotes(rawVal));
  }

  return entries;
}

async function readTrimmedTokenFile(filePath: string): Promise<string | undefined> {
  try {
    const content = await fs.readFile(filePath, "utf8");
    const trimmed = content.trim();

    return trimmed.length > 0 ? trimmed : undefined;
  } catch (error) {
    const parsedErr = ErrnoSchema.safeParse(error);

    if (!parsedErr.success || parsedErr.data.code !== "ENOENT") {
      console.debug(`1Password token file not read at ${filePath}`, error);
    }

    return undefined;
  }
}

export async function discoverOpServiceAccountToken(
  env: Readonly<Record<string, string | undefined>>,
  homeDir: string,
): Promise<string | undefined> {
  const envToken = env["OP_SERVICE_ACCOUNT_TOKEN"]?.trim();

  if (envToken !== undefined && envToken.length > 0) {
    return envToken;
  }

  const overridePath = env["BIGBOI_OP_TOKEN_FILE"]?.trim();

  if (overridePath !== undefined && overridePath.length > 0) {
    const fromOverride = await readTrimmedTokenFile(overridePath);

    if (fromOverride !== undefined) {
      return fromOverride;
    }
  }

  const fleetTokenPath = path.join(homeDir, ".fleet", "op-service-account.token");

  return readTrimmedTokenFile(fleetTokenPath);
}

function classifyOpReference(
  rawVal: string,
): { readonly ref: string; readonly optional: boolean } | null {
  if (rawVal.startsWith(OP_PREFIX)) {
    return { ref: rawVal, optional: false };
  }

  if (rawVal.startsWith(OP_OPTIONAL_PREFIX)) {
    return { ref: `${OP_PREFIX}${rawVal.slice(OP_OPTIONAL_PREFIX.length)}`, optional: true };
  }

  return null;
}

export async function loadRuntimeEnv(options?: LoadRuntimeEnvOptions): Promise<LoadedRuntimeEnv> {
  const baseEnv = options?.baseEnv ?? process.env;
  const homeDir = options?.homeDir ?? baseEnv["HOME"] ?? os.homedir();

  const configFilePath =
    options?.configFilePath ??
    baseEnv["BIGBOI_CONFIG_FILE"] ??
    path.join(homeDir, ".config", "big-boi", "config.env");

  const merged = new Map<string, string>();
  let configFileLoaded: string | null = null;

  try {
    const fileContent = await fs.readFile(configFilePath, "utf8");
    configFileLoaded = configFilePath;

    for (const [k, v] of parseEnvFile(fileContent)) {
      merged.set(k, v);
    }
  } catch (error) {
    const parsedErr = ErrnoSchema.safeParse(error);

    if (!parsedErr.success || parsedErr.data.code !== "ENOENT") {
      throw error;
    }
  }

  for (const [k, v] of Object.entries(baseEnv)) {
    if (v !== undefined && v.length > 0) {
      merged.set(k, v);
    }
  }

  const envToken = baseEnv["OP_SERVICE_ACCOUNT_TOKEN"]?.trim();
  const discoveredToken = await discoverOpServiceAccountToken(baseEnv, homeDir);

  const opTokenSource: LoadedRuntimeEnv["opTokenSource"] =
    envToken !== undefined && envToken.length > 0
      ? "env"
      : discoveredToken !== undefined
        ? "file"
        : "none";

  const opRunner = options?.opRunner ?? createCliOpSecretRunner(baseEnv["OP_BIN"] ?? "op");
  const secretCache = new Map<string, string>();
  const resolvedValues = new Map<string, string>();
  const resolvedOpRefs: string[] = [];
  const skippedOptionalOpRefs: string[] = [];

  for (const [key, rawVal] of merged.entries()) {
    const refSpec = classifyOpReference(rawVal);

    if (refSpec === null) {
      resolvedValues.set(key, rawVal);

      continue;
    }

    const cached = secretCache.get(refSpec.ref);

    if (cached !== undefined) {
      resolvedValues.set(key, cached);

      continue;
    }

    try {
      const secret = await opRunner.readSecret(refSpec.ref, discoveredToken);

      if (secret.length === 0) {
        if (refSpec.optional) {
          skippedOptionalOpRefs.push(refSpec.ref);

          continue;
        }

        throw new Error(`1Password returned an empty secret for ${refSpec.ref}`);
      }

      secretCache.set(refSpec.ref, secret);
      resolvedValues.set(key, secret);
      resolvedOpRefs.push(refSpec.ref);
    } catch (error) {
      if (refSpec.optional) {
        skippedOptionalOpRefs.push(refSpec.ref);

        continue;
      }

      const reason = error instanceof Error ? error.message : String(error);

      throw new Error(
        `Failed to resolve 1Password ref ${refSpec.ref}. Ensure op CLI is installed and ~/.fleet/op-service-account.token is configured via 'fleet assistant op-setup'. (${reason})`,
        { cause: error },
      );
    }
  }

  return {
    values: resolvedValues,
    configFileLoaded,
    resolvedOpRefs,
    skippedOptionalOpRefs,
    opTokenSource,
  };
}

export function applyLoadedEnvToProcess(
  loaded: LoadedRuntimeEnv,
  targetEnv: NodeJS.ProcessEnv = process.env,
): void {
  for (const [key, value] of loaded.values.entries()) {
    const existing = targetEnv[key];

    if (
      existing === undefined ||
      existing.length === 0 ||
      existing.startsWith(OP_PREFIX) ||
      existing.startsWith(OP_OPTIONAL_PREFIX)
    ) {
      targetEnv[key] = value;
    }
  }
}
