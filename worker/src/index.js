const OWNER = "szxypi";
const REPO = "synology-spk-repo";
const PAGES_BASE = `https://${OWNER}.github.io/${REPO}`;
const RAW_CATALOG_URL = `https://raw.githubusercontent.com/${OWNER}/${REPO}/main/site/packages.json`;
const RELEASE_BASE = `https://github.com/${OWNER}/${REPO}/releases/download`;

const SAFE_TAG_RE = /^[a-zA-Z0-9._-]{1,128}$/;
const SAFE_SPK_RE = /^[a-zA-Z0-9._-]{1,128}\.spk$/;
const SAFE_ICON_RE = /^[a-zA-Z0-9._-]{1,128}\.png$/;

async function fetchCatalog() {
  for (const url of [`${PAGES_BASE}/packages.json`, RAW_CATALOG_URL]) {
    try {
      const resp = await fetch(url, {
        headers: { "user-agent": "synology-spk-repo-worker/1.0" },
        cf: { cacheTtl: 180, cacheEverything: true },
      });
      if (resp.ok) {
        return await resp.json();
      }
    } catch (_) {
      // try fallback
    }
  }
  return { packages: [] };
}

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
      // ignore malformed body
    }
  }
  return params;
}

function buildDsmPayload(catalog, params, origin) {
  const reqArch = (params.get("arch") || "").trim().toLowerCase();
  const reqMajor = parseInt(params.get("major") || "7", 10);
  const channel = (params.get("package_update_channel") || "stable").toLowerCase();

  const out = [];
  for (const item of catalog.packages || []) {
    if (!Number.isNaN(reqMajor) && reqMajor < 7) continue;
    if (item.beta && channel !== "beta") continue;

    const archs = (item._archs || []).map((a) => a.toLowerCase());
    if (reqArch && archs.length > 0 && !archs.includes("noarch") && !archs.includes(reqArch)) {
      continue;
    }

    const icon72 = `${origin}/icons/${item.package}_72.png`;
    const icon256 = `${origin}/icons/${item.package}_256.png`;
    const link =
      item._tag && item._filename
        ? `${origin}/download/${encodeURIComponent(item._tag)}/${encodeURIComponent(item._filename)}`
        : item.link;

    out.push({
      package: item.package,
      version: item.version,
      dname: item.dname,
      desc: item.desc,
      link,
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
    });
  }
  return { packages: out };
}

export default {
  async fetch(request) {
    const url = new URL(request.url);
    const { pathname, origin } = url;

    // 1. Proxy SPK downloads strictly from szxypi/synology-spk-repo GitHub Releases
    if (pathname.startsWith("/download/")) {
      const parts = pathname.slice("/download/".length).split("/");
      if (parts.length !== 2 || !SAFE_TAG_RE.test(parts[0]) || !SAFE_SPK_RE.test(parts[1])) {
        return new Response("Invalid download path", { status: 400 });
      }
      const upstreamUrl = `${RELEASE_BASE}/${parts[0]}/${parts[1]}`;
      const upstream = await fetch(upstreamUrl, {
        method: request.method === "HEAD" ? "HEAD" : "GET",
        redirect: "follow",
        headers: { "user-agent": "synology-spk-repo-worker/1.0" },
        cf: { cacheTtl: 86400, cacheEverything: true },
      });
      if (!upstream.ok) {
        return new Response("SPK not found", { status: upstream.status });
      }
      const headers = new Headers();
      headers.set("content-type", "application/octet-stream");
      headers.set("content-disposition", `attachment; filename="${parts[1]}"`);
      headers.set("cache-control", "public, max-age=86400");
      const cl = upstream.headers.get("content-length");
      if (cl) headers.set("content-length", cl);
      return new Response(request.method === "HEAD" ? null : upstream.body, {
        status: 200,
        headers,
      });
    }

    // 2. Proxy package icons
    if (pathname.startsWith("/icons/")) {
      const iconName = pathname.slice("/icons/".length);
      if (!SAFE_ICON_RE.test(iconName)) {
        return new Response("Invalid icon path", { status: 400 });
      }
      const upstream = await fetch(`${PAGES_BASE}/icons/${iconName}`, {
        cf: { cacheTtl: 3600, cacheEverything: true },
      });
      if (!upstream.ok) {
        return new Response("Icon not found", { status: upstream.status });
      }
      return new Response(upstream.body, {
        status: 200,
        headers: {
          "content-type": "image/png",
          "cache-control": "public, max-age=3600",
        },
      });
    }

    // 3. Raw packages.json
    if (pathname === "/packages.json") {
      const catalog = await fetchCatalog();
      return new Response(JSON.stringify(catalog, null, 2), {
        status: 200,
        headers: {
          "content-type": "application/json; charset=utf-8",
          "cache-control": "public, max-age=180",
        },
      });
    }

    // 4. Synology Package Center POST/GET feed endpoint ("/" or "/spk")
    const isDsmQuery =
      request.method === "POST" ||
      pathname === "/spk" ||
      url.searchParams.has("arch") ||
      url.searchParams.has("major") ||
      url.searchParams.has("unique") ||
      url.searchParams.has("package_update_channel") ||
      (request.headers.get("user-agent") || "").toLowerCase().includes("synology");

    if ((pathname === "/" || pathname === "/spk") && isDsmQuery) {
      const params = await parseDsmParams(request);
      const catalog = await fetchCatalog();
      const payload = buildDsmPayload(catalog, params, origin);
      console.log(
        JSON.stringify({
          event: "dsm_feed_request",
          method: request.method,
          arch: params.get("arch") || "",
          major: params.get("major") || "",
          count: payload.packages.length,
        })
      );
      return new Response(JSON.stringify(payload), {
        status: 200,
        headers: {
          "content-type": "application/json; charset=utf-8",
          "cache-control": "public, max-age=180",
        },
      });
    }

    // 5. Human browser GET "/" -> serve showcase HTML page from GitHub Pages
    if (pathname === "/" || pathname === "/index.html") {
      const upstream = await fetch(`${PAGES_BASE}/index.html`, {
        cf: { cacheTtl: 180, cacheEverything: true },
      });
      if (!upstream.ok) {
        return new Response("Synology SPK Repository Online", { status: 200 });
      }
      return new Response(upstream.body, {
        status: 200,
        headers: {
          "content-type": "text/html; charset=utf-8",
          "cache-control": "public, max-age=180",
        },
      });
    }

    return new Response("Not Found", { status: 404 });
  },
};
