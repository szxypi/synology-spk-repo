// Cloudflare Pages Function: handles Synology DSM 7 Package Center POST & GET requests at "/".
// - When DSM sends POST (or GET with ?arch= / ?major= / ?unique= / ?package_update_channel=),
//   filters site/packages.json by arch & DSM version and returns Synology-compatible JSON.
// - When a human browser visits GET "/", passes through to static site/index.html.

async function parseDsmParams(request) {
  const url = new URL(request.url);
  const params = new URLSearchParams(url.search);
  if (request.method === "POST") {
    const ct = (request.headers.get("content-type") || "").toLowerCase();
    try {
      const text = await request.text();
      if (ct.includes("application/json")) {
        const obj = JSON.parse(text || "{}");
        for (const [k, v] of Object.entries(obj)) {
          if (v !== undefined && v !== null) params.set(k, String(v));
        }
      } else if (text) {
        const bodyParams = new URLSearchParams(text);
        for (const [k, v] of bodyParams.entries()) {
          params.set(k, v);
        }
      }
    } catch (_) {
      // Ignore malformed body and fall back to returning all compatible packages
    }
  }
  return params;
}

function buildDsmResponse(rawCatalog, params, origin) {
  const reqArch = (params.get("arch") || "").trim().toLowerCase();
  const reqMajor = parseInt(params.get("major") || "7", 10);
  const channel = (params.get("package_update_channel") || "stable").toLowerCase();

  const out = [];
  for (const item of rawCatalog.packages || []) {
    // DSM major version check (all packages target DSM 7+)
    if (!Number.isNaN(reqMajor) && reqMajor < 7) {
      continue;
    }
    // Beta channel filtering
    if (item.beta && channel !== "beta") {
      continue;
    }
    // Architecture filtering
    const archs = (item._archs || []).map((a) => a.toLowerCase());
    if (reqArch && archs.length > 0 && !archs.includes("noarch") && !archs.includes(reqArch)) {
      continue;
    }

    // Rewrite icons to current origin so thumbnails load reliably via CF Pages / custom domain
    const icon72 = `${origin}/icons/${item.package}_72.png`;
    const icon256 = `${origin}/icons/${item.package}_256.png`;

    const clean = {
      package: item.package,
      version: item.version,
      dname: item.dname,
      desc: item.desc,
      link: item.link,
      md5: item.md5,
      size: item.size,
      thumbnail: [icon72, icon256],
      thumbnail_retina: [icon256, icon256],
      snapshot: item.snapshot || [],
      qinst: Boolean(item.qinst),
      qstart: Boolean(item.qstart),
      qupgrade: Boolean(item.qupgrade),
      startable: item.startable || "yes",
      depsers: item.depsers ?? null,
      deppkgs: item.deppkgs ?? null,
      conflictpkgs: item.conflictpkgs ?? null,
      maintainer: item.maintainer,
      maintainer_url: item.maintainer_url,
      distributor: item.distributor,
      distributor_url: item.distributor_url,
      changelog: item.changelog || "",
      beta: Boolean(item.beta),
    };
    out.push(clean);
  }
  return { packages: out };
}

export async function onRequest(context) {
  const { request, env } = context;
  const url = new URL(request.url);
  const isDsmQuery =
    request.method === "POST" ||
    url.searchParams.has("arch") ||
    url.searchParams.has("major") ||
    url.searchParams.has("unique") ||
    url.searchParams.has("package_update_channel") ||
    (request.headers.get("user-agent") || "").toLowerCase().includes("synology");

  if (!isDsmQuery && request.method === "GET") {
    return context.next();
  }

  const params = await parseDsmParams(request);
  const assetResp = await env.ASSETS.fetch(new URL("/packages.json", url.origin));
  if (!assetResp.ok) {
    return new Response(JSON.stringify({ packages: [] }), {
      status: 200,
      headers: { "content-type": "application/json; charset=utf-8" },
    });
  }
  const catalog = await assetResp.json();
  const payload = buildDsmResponse(catalog, params, url.origin);

  return new Response(JSON.stringify(payload), {
    status: 200,
    headers: {
      "content-type": "application/json; charset=utf-8",
      "cache-control": "public, max-age=300",
    },
  });
}
