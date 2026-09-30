import { APIError } from "../../lib/api";

/** Saves a blob under a name through a temporary link; the one place the page touches the DOM to download. */
export function saveBlob(blob: Blob, filename: string): void {
  const objectURL = URL.createObjectURL(blob);
  const a = document.createElement("a");
  a.href = objectURL;
  a.download = filename;
  document.body.appendChild(a);
  a.click();
  a.remove();
  URL.revokeObjectURL(objectURL);
}

const FILENAME = /filename\*?=(?:UTF-8'')?"?([^";]+)"?/i;

/**
 * Fetches an export with the session cookie and saves it. The file is streamed by the server and buffered
 * here (as web/ does), so the whole file is in memory before it is saved. Throws an APIError carrying the
 * server's message on a non-2xx.
 */
export async function downloadFile(
  url: string,
  fallbackName: string,
  save: (blob: Blob, filename: string) => void = saveBlob,
): Promise<{ filename: string; bytes: number }> {
  const res = await fetch(url, { credentials: "include" });
  if (!res.ok) {
    let code = "unknown";
    let message = res.statusText;
    try {
      const body = await res.json();
      code = body?.error?.code ?? code;
      message = body?.error?.message ?? message;
    } catch {
      // A non-JSON error body: the status text stands.
    }
    throw new APIError(res.status, code, message);
  }
  const blob = await res.blob();
  const filename =
    FILENAME.exec(res.headers.get("content-disposition") ?? "")?.[1] ??
    fallbackName;
  save(blob, filename);
  return { filename, bytes: blob.size };
}
