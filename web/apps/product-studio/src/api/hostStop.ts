/**
 * Stopping Product Studio from its own page: POST /api/host/stop. The host answers 202 and then stops the way it does in
 * the terminal (every interview is ended first). The page then shows only that it is stopped and how to open it again.
 * Plain functions, so the unit tests run them without a browser.
 */

export const HOST_STOP_PATH = "/api/host/stop";
const CSRF_HEADER = "X-MACH-CSRF";

/** The parts of GET /api/session this reads. */
export interface SessionLike {
  csrf_token?: string | null;
  capabilities?: Record<string, unknown> | null;
}

/** Whether this host says the page may stop it (`capabilities.host_stop`). */
export function canStopHost(session: SessionLike | null | undefined): boolean {
  return session?.capabilities?.host_stop === true;
}

/**
 * The command that opens Product Studio in Claude Code, from the same install as `continue_command`
 * ("/mach:studio continue" with the plugin, "/mach-studio continue" in a project install).
 */
export function openCommand(session: SessionLike | null | undefined): string {
  const continueCommand = session?.capabilities?.continue_command;
  if (typeof continueCommand === "string") {
    const match = continueCommand.trim().match(/^(\/[a-z:-]+) continue$/);
    if (match?.[1]) return match[1];
  }
  return "/mach-studio";
}

/** What the stopped page says. */
export function stoppedWords(session: SessionLike | null | undefined): string {
  return `Product Studio is stopped. ${openCommand(session)} in Claude Code opens it again.`;
}

export type HostStopResult = { ok: true } | { ok: false; message: string };

export type Fetcher = (url: string, init: RequestInit) => Promise<{ status: number; json(): Promise<unknown> }>;

/** POST /api/host/stop with this session's CSRF token, as every other write. */
export async function requestHostStop(session: SessionLike | null | undefined, fetcher: Fetcher = (url, init) => fetch(url, init)): Promise<HostStopResult> {
  const command = openCommand(session);
  const token = session?.csrf_token;
  if (!token) return { ok: false, message: `Product Studio could not be stopped from this page. ${command} stop in Claude Code stops it.` };
  let response: { status: number; json(): Promise<unknown> };
  try {
    response = await fetcher(HOST_STOP_PATH, {
      method: "POST",
      headers: { Accept: "application/json", "Content-Type": "application/json", [CSRF_HEADER]: token },
      body: "{}",
      credentials: "same-origin",
      cache: "no-store",
      redirect: "error",
    });
  } catch {
    return { ok: false, message: `Product Studio did not answer. ${command} stop in Claude Code stops it.` };
  }
  if (response.status === 202) return { ok: true };
  let said: string | null = null;
  try {
    const body = (await response.json()) as { error?: { message?: unknown } } | null;
    said = typeof body?.error?.message === "string" ? body.error.message : null;
  } catch {
    said = null;
  }
  return { ok: false, message: said ?? `Product Studio did not stop. ${command} stop in Claude Code stops it.` };
}
