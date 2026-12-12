// Vercel Serverless Function: supports Synology DSM 7 Package Center POST & GET requests.
const fs = require("fs");
const path = require("path");

function getParams(req) {
  const params = new URLSearchParams();
  if (req.query) {
    for (const [k, v] of Object.entries(req.query)) {
      if (Array.isArray(v)) params.set(k, v[0]);
      else if (v !== undefined) params.set(k, String(v));
    }
  }
  if (req.method === "POST" && req.body) {
    if (typeof req.body === "string") {
      const bp = new URLSearchParams(req.body);
      for (const [k, v] of bp.entries()) params.set(k, v);
    } else if (typeof req.body === "object") {
      for (const [k, v] of Object.entries(req.body)) {
        if (v !== undefined && v !== null) params.set(k, String(v));
      }
    }
  }
  return params;
}

function filterCatalog(rawCatalog, params, origin) {
  const reqArch = (params.get("arch") || "").trim().toLowerCase();
  const reqMajor = parseInt(params.get("major") || "7", 10);
  const channel = (params.get("package_update_channel") || "stable").toLowerCase();

  const packages = [];
  for (const item of rawCatalog.packages || []) {
    if (!Number.isNaN(reqMajor) && reqMajor < 7) continue;
    if (item.beta && channel !== "beta") continue;

    const archs = (item._archs || []).map((a) => a.toLowerCase());
    if (reqArch && archs.length > 0 && !archs.includes("noarch") && !archs.includes(reqArch)) {
      continue;
    }

    const icon72 = `${origin}/icons/${item.package}_72.png`;
    const icon256 = `${origin}/icons/${item.package}_256.png`;
    packages.push({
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
    });
  }
  return { packages };
}

module.exports = (req, res) => {
  const params = getParams(req);
  const proto = req.headers["x-forwarded-proto"] || "https";
  const host = req.headers["x-forwarded-host"] || req.headers.host || "localhost";
  const origin = `${proto}://${host}`;
  const reqPath = (req.url || "/").split("?")[0];

  const isDsmQuery =
    req.method === "POST" ||
    reqPath === "/spk" ||
    params.has("arch") ||
    params.has("major") ||
    params.has("unique") ||
    params.has("package_update_channel") ||
    (req.headers["user-agent"] || "").toLowerCase().includes("synology");

  if (!isDsmQuery && req.method === "GET") {
    const htmlPath = path.join(process.cwd(), "site", "index.html");
    res.setHeader("Content-Type", "text/html; charset=utf-8");
    res.status(200).send(fs.readFileSync(htmlPath, "utf8"));
    return;
  }

  const catalogPath = path.join(process.cwd(), "site", "packages.json");
  const rawCatalog = JSON.parse(fs.readFileSync(catalogPath, "utf8"));
  const payload = filterCatalog(rawCatalog, params, origin);
  res.setHeader("Content-Type", "application/json; charset=utf-8");
  res.setHeader("Cache-Control", "public, max-age=300");
  res.status(200).json(payload);
};
