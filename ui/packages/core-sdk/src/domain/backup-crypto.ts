export const BACKUP_CRYPTO_FORMAT = "ownline-backup-v1";
export const BACKUP_PBKDF2_ITERATIONS = 600000;

export interface EncryptedBackupEnvelope {
  format: typeof BACKUP_CRYPTO_FORMAT;
  kdf: "PBKDF2-SHA256";
  iterations: number;
  cipher: "AES-256-GCM";
  salt: string;
  iv: string;
  ciphertext: string;
}

function bytesToBase64(bytes: Uint8Array): string {
  let bin = "";
  for (let i = 0; i < bytes.length; i += 1) {
    bin += String.fromCharCode(bytes[i]);
  }
  return btoa(bin);
}

function base64ToBytes(b64: string): Uint8Array {
  const bin = atob(b64);
  const out = new Uint8Array(bin.length);
  for (let i = 0; i < bin.length; i += 1) {
    out[i] = bin.charCodeAt(i);
  }
  return out;
}

function getSubtle(): SubtleCrypto {
  const subtle = globalThis.crypto?.subtle;
  if (!subtle) {
    throw new Error("WebCrypto subtle API is unavailable in this context");
  }
  return subtle;
}

async function deriveAesKey(passphrase: string, salt: Uint8Array, iterations: number): Promise<CryptoKey> {
  const subtle = getSubtle();
  const baseKey = await subtle.importKey(
    "raw",
    new TextEncoder().encode(passphrase),
    "PBKDF2",
    false,
    ["deriveKey"],
  );
  return subtle.deriveKey(
    { name: "PBKDF2", salt: salt as BufferSource, iterations, hash: "SHA-256" },
    baseKey,
    { name: "AES-GCM", length: 256 },
    false,
    ["encrypt", "decrypt"],
  );
}

export function isEncryptedBackupEnvelope(obj: unknown): obj is EncryptedBackupEnvelope {
  if (!obj || typeof obj !== "object") return false;
  const r = obj as Record<string, unknown>;
  return (
    r.format === BACKUP_CRYPTO_FORMAT &&
    r.kdf === "PBKDF2-SHA256" &&
    r.cipher === "AES-256-GCM" &&
    typeof r.iterations === "number" &&
    typeof r.salt === "string" &&
    typeof r.iv === "string" &&
    typeof r.ciphertext === "string"
  );
}

export async function encryptBackupPayload(
  payload: unknown,
  passphrase: string,
): Promise<EncryptedBackupEnvelope> {
  const pass = String(passphrase || "");
  if (pass.length < 8) {
    throw new Error("Backup passphrase must be at least 8 characters");
  }
  const salt = new Uint8Array(16);
  const iv = new Uint8Array(12);
  globalThis.crypto.getRandomValues(salt);
  globalThis.crypto.getRandomValues(iv);

  const key = await deriveAesKey(pass, salt, BACKUP_PBKDF2_ITERATIONS);
  const plaintext = new TextEncoder().encode(JSON.stringify(payload));
  const encrypted = await getSubtle().encrypt({ name: "AES-GCM", iv }, key, plaintext);

  return {
    format: BACKUP_CRYPTO_FORMAT,
    kdf: "PBKDF2-SHA256",
    iterations: BACKUP_PBKDF2_ITERATIONS,
    cipher: "AES-256-GCM",
    salt: bytesToBase64(salt),
    iv: bytesToBase64(iv),
    ciphertext: bytesToBase64(new Uint8Array(encrypted)),
  };
}

export async function decryptBackupPayload(
  envelope: unknown,
  passphrase: string,
): Promise<unknown> {
  if (
    envelope &&
    typeof envelope === "object" &&
    "version" in envelope &&
    (envelope as Record<string, unknown>).version !== 1
  ) {
    throw new Error("Unsupported backup envelope version");
  }
  if (!isEncryptedBackupEnvelope(envelope)) {
    throw new Error("Unsupported backup envelope format");
  }
  if (envelope.iterations !== BACKUP_PBKDF2_ITERATIONS) {
    throw new Error(`Unexpected PBKDF2 iteration count: ${envelope.iterations}`);
  }
  const salt = base64ToBytes(envelope.salt);
  const iv = base64ToBytes(envelope.iv);
  const ciphertext = base64ToBytes(envelope.ciphertext);
  if (salt.length !== 16 || iv.length !== 12 || ciphertext.length < 16) {
    throw new Error("Malformed backup cryptographic parameters");
  }
  const key = await deriveAesKey(String(passphrase || ""), salt, envelope.iterations);
  const decrypted = await getSubtle().decrypt(
    { name: "AES-GCM", iv: iv as BufferSource },
    key,
    ciphertext as BufferSource,
  );
  return JSON.parse(new TextDecoder().decode(decrypted));
}

export const encrypt = encryptBackupPayload;
export const decrypt = decryptBackupPayload;
