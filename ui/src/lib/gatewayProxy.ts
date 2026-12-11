import { NextRequest } from "next/server";

export async function proxyToGateway(
  req: NextRequest,
  prefix: "api" | "v1",
  pathSegments: string[]
): Promise<Response> {
  const base = (process.env.ZROUTE_GATEWAY_URL || "http://127.0.0.1:20128").replace(/\/+$/, "");
  const suffix = pathSegments.length > 0 ? `/${pathSegments.join("/")}` : "";
  const target = `${base}/${prefix}${suffix}${req.nextUrl.search}`;

  const headers = new Headers();
  req.headers.forEach((value, key) => {
    const lower = key.toLowerCase();
    if (lower !== "host" && lower !== "connection" && lower !== "content-length") {
      headers.set(key, value);
    }
  });

  const hasBody = req.method !== "GET" && req.method !== "HEAD";
  const body = hasBody ? await req.arrayBuffer() : undefined;

  const upstream = await fetch(target, {
    method: req.method,
    headers,
    body,
    redirect: "manual",
  });

  const respHeaders = new Headers();
  upstream.headers.forEach((value, key) => {
    const lower = key.toLowerCase();
    if (lower !== "transfer-encoding" && lower !== "connection") {
      respHeaders.set(key, value);
    }
  });

  return new Response(upstream.body, {
    status: upstream.status,
    statusText: upstream.statusText,
    headers: respHeaders,
  });
}
