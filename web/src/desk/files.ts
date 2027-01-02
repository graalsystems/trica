// What the page checks of a file before it leaves (ADR 0088). The server decides from the
// content and has the last word; this only spares a person a long upload that would be refused.
import type { Attachment } from "./api";

/** The most a file holds, as the server's limit (10 MiB). */
export const MAX_FILE_BYTES = 10 << 20;

const EXTENSIONS = ["pdf", "png", "jpg", "jpeg", "txt", "text"];
const TYPES = ["application/pdf", "image/png", "image/jpeg", "text/plain"];

/** The message key of what is wrong with a file, or null. */
export function fileProblem(file: { name: string; size: number; type: string }): "empty" | "tooLarge" | "badType" | null {
  if (file.size === 0) return "empty";
  if (file.size > MAX_FILE_BYTES) return "tooLarge";
  const ext = file.name.includes(".") ? (file.name.split(".").pop() ?? "").toLowerCase() : "";
  // A browser may give no type at all; a type it gives that is not on the list is refused.
  if (file.type !== "" && !TYPES.includes(file.type)) return "badType";
  if (file.type === "" && !EXTENSIONS.includes(ext)) return "badType";
  return null;
}

/** A size as a reader writes it: 12 B, 3.4 KiB, 1.2 MiB. */
export function sizeOf(bytes: number, decimal: (n: number) => string): string {
  if (bytes < 1024) return `${decimal(bytes)} B`;
  if (bytes < 1024 * 1024) return `${decimal(Math.round(bytes / 102.4) / 10)} KiB`;
  return `${decimal(Math.round(bytes / 104857.6) / 10)} MiB`;
}

/** Saves an attachment the person asked for: fetched with their credential, then offered as a download, never shown. */
export async function save(blob: Blob, name: string): Promise<void> {
  const url = URL.createObjectURL(new Blob([blob], { type: "application/octet-stream" }));
  const link = document.createElement("a");
  link.href = url;
  link.download = name;
  document.body.append(link);
  link.click();
  link.remove();
  setTimeout(() => URL.revokeObjectURL(url), 0);
}

export type { Attachment };
