import { NextRequest, NextResponse } from "next/server";

const gateway = process.env.GATEWAY_URL ?? "http://127.0.0.1:8080";
const roots = new Set(["auth", "identity", "menu", "reservations", "booking", "orders", "cart",
  "payments", "kitchen", "notifications", "loyalty", "reviews", "analytics"]);

const sessionCookie = "tableorder_session";
const refreshCookie = "tableorder_refresh";

export const dynamic = "force-dynamic";

export async function GET(request: NextRequest, context: RouteContext<"/api/[...path]">) {
  return forward(request, (await context.params).path);
}

export const POST = GET;
export const PATCH = GET;
export const PUT = GET;
export const DELETE = GET;

async function forward(request: NextRequest, path: string[]) {
  if (!roots.has(path[0]) || path.some((part) => !/^[a-zA-Z0-9._-]+$/.test(part) || part === "." || part === "..")) {
    return NextResponse.json({ error: "Маршрут не найден" }, { status: 404 });
  }

  const route = path.join("/");
  if (route === "payments/webhook") {
    return NextResponse.json({ error: "Маршрут не найден" }, { status: 404 });
  }

  const method = request.method;
  const changes = method !== "GET";
  if (changes && !validOrigin(request)) {
    return NextResponse.json({ error: "Источник запроса не разрешён" }, { status: 403 });
  }

  const headers = new Headers({ Accept: "application/json" });
  const access = request.cookies.get(sessionCookie)?.value;
  if (route === "auth/me" && !access && !request.cookies.has(refreshCookie)) {
    return NextResponse.json(null, { headers: { "Cache-Control": "no-store" } });
  }
  if (access) headers.set("Authorization", `Bearer ${access}`);
  const refresh = route === "auth/refresh" || route === "auth/logout";
  const declaredLength = Number(request.headers.get("content-length"));
  if (declaredLength > 128 * 1024) return NextResponse.json({ error: "Слишком большой запрос" }, { status: 413 });

  let body: string | undefined;
  if (changes) {
    headers.set("Content-Type", "application/json");
    body = refresh
      ? JSON.stringify({ refresh_token: request.cookies.get(refreshCookie)?.value ?? "" })
      : await request.text();
    if (new TextEncoder().encode(body).length > 128 * 1024) {
      return NextResponse.json({ error: "Слишком большой запрос" }, { status: 413 });
    }
  }

  let backend: Response;
  try {
    backend = await fetch(`${gateway}/v1/${route}${request.nextUrl.search}`, {
      method, headers, body, cache: "no-store", signal: AbortSignal.timeout(6000),
    });
  } catch {
    return NextResponse.json({ error: "Сервис недоступен. Попробуйте ещё раз." }, { status: 503 });
  }

  if (backend.ok && (route === "auth/login" || route === "auth/register" || route === "auth/refresh")) {
    const session = await backend.json();
    const response = NextResponse.json(session.user, { status: backend.status });
    const flags = {
      httpOnly: true, secure: request.nextUrl.protocol === "https:",
      sameSite: "lax" as const, path: "/",
    };
    response.cookies.set(sessionCookie, session.access_token, { ...flags, maxAge: 20 * 60 });
    response.cookies.set(refreshCookie, session.refresh_token, { ...flags, path: "/api/auth", maxAge: 7 * 86400 });
    return response;
  }

  const response = new NextResponse(backend.body, {
    status: backend.status,
    headers: {
      "Content-Type": backend.headers.get("Content-Type") ?? "application/json",
      "Cache-Control": "no-store",
    },
  });
  if (route === "auth/logout") {
    response.cookies.set(sessionCookie, "", { path: "/", maxAge: 0 });
    response.cookies.set(refreshCookie, "", { path: "/api/auth", maxAge: 0 });
  }
  return response;
}

function validOrigin(request: NextRequest) {
  const origin = request.headers.get("origin");
  if (origin === null) return true; // Non-browser tools have no ambient cookies.
  try {
    const canonical = new URL(origin);
    return canonical.host === request.headers.get("host") &&
      (canonical.protocol === "http:" || canonical.protocol === "https:");
  } catch {
    return false;
  }
}
