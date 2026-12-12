// Explicit JSON endpoint at /spk (always returns Synology Package Source JSON for both GET and POST).
import { onRequest as rootHandler } from "./index.js";

export async function onRequest(context) {
  const url = new URL(context.request.url);
  if (!url.searchParams.has("arch") && context.request.method === "GET") {
    url.searchParams.set("major", url.searchParams.get("major") || "7");
  }
  const req = new Request(url.toString(), context.request);
  return rootHandler({ ...context, request: req });
}
