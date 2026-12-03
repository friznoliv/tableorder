import { User } from "./model";

export class APIError extends Error {
  constructor(public readonly status: number, message: string) {
    super(message);
  }
}

let refreshing: Promise<Response> | undefined;

export async function api<T>(path: string, method = "GET", data?: unknown): Promise<T> {
  const send = () => fetch("/api/" + path, {
    method,
    headers: { "Content-Type": "application/json" },
    body: data === undefined ? undefined : JSON.stringify(data),
    cache: "no-store",
  });
  let response = await send();
  if (response.status === 401 && !/^auth\/(login|register|logout|refresh)$/.test(path)) {
    refreshing ??= fetch("/api/auth/refresh", { method: "POST" }).finally(() => { refreshing = undefined; });
    if ((await refreshing).ok) response = await send();
  }
  if (!response.ok) {
    const error = await response.json().catch(() => undefined);
    throw new APIError(response.status, error?.error ?? "Сервис недоступен. Попробуйте ещё раз.");
  }
  return response.status === 204 ? undefined as T : response.json();
}

export async function currentUser() {
  try {
    return await api<User>("auth/me");
  } catch (error) {
    if (error instanceof APIError && error.status === 401) return null;
    throw error;
  }
}

export function socketURL(orderID: string) {
  const base = process.env.NEXT_PUBLIC_WS_URL ||
    `${location.protocol === "https:" ? "wss:" : "ws:"}//${location.hostname}:8080`;
  return base.replace(/\/$/, "") + "/v1/ws/orders/" + encodeURIComponent(orderID);
}

export function message(error: unknown) {
  return error instanceof Error ? error.message : "Произошла ошибка. Попробуйте ещё раз.";
}
