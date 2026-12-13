var PASSTHROUGH_PREFIXES = [
  "/assets/",
  "/media/",
  "/images/",
  "/_astro/",
  "/data/",
  "/pagefind/",
  "/api/",
  "/favicon",
  "/robots.txt",
  "/rss.xml",
  "/manifest.json",
  "/sw.js",
];

var APEX_ONLY_PREFIXES = [
  "/resume",
  "/faq",
  "/privacy",
  "/terms",
  "/events",
  "/interest",
  "/hall-of-media",
  "/changelogs",
  "/change-logs",
  "/documentations",
];

function startsWithAny(uri, prefixes) {
  for (var i = 0; i < prefixes.length; i++) {
    if (uri.indexOf(prefixes[i]) === 0) {
      return true;
    }
  }
  return false;
}

function matchesSegmentPrefix(uri, prefix) {
  return uri === prefix || uri.indexOf(prefix + "/") === 0;
}

function matchesAnySegmentPrefix(uri, prefixes) {
  for (var i = 0; i < prefixes.length; i++) {
    if (matchesSegmentPrefix(uri, prefixes[i])) {
      return true;
    }
  }
  return false;
}

function formatQueryString(qs) {
  if (!qs) {
    return "";
  }
  var parts = [];
  for (var key in qs) {
    if (Object.prototype.hasOwnProperty.call(qs, key)) {
      var entry = qs[key];
      if (entry && entry.multiValue) {
        for (var j = 0; j < entry.multiValue.length; j++) {
          parts.push(encodeURIComponent(key) + "=" + encodeURIComponent(entry.multiValue[j].value));
        }
      } else if (entry && entry.value !== undefined) {
        if (entry.value === "") {
          parts.push(encodeURIComponent(key));
        } else {
          parts.push(encodeURIComponent(key) + "=" + encodeURIComponent(entry.value));
        }
      }
    }
  }
  return parts.length > 0 ? "?" + parts.join("&") : "";
}

function normalizeLegacyAliases(uri) {
  if (uri === "/documentations" || uri === "/documentations/") {
    return "/docs/";
  }
  if (uri.indexOf("/documentations/") === 0) {
    return "/docs" + uri.slice("/documentations".length);
  }
  if (uri === "/change-logs" || uri === "/change-logs/") {
    return "/changelogs/";
  }
  if (uri.indexOf("/change-logs/") === 0) {
    return "/changelogs" + uri.slice("/change-logs".length);
  }
  if (uri === "/interest/rss" || uri === "/interest/rss/") {
    return "/interest/rss.xml";
  }
  if (uri === "/interest/json" || uri === "/interest/json/") {
    return "/interest/feed.json";
  }
  return uri;
}

var STATIC_FILE_EXTENSIONS = [
  ".html",
  ".css",
  ".js",
  ".mjs",
  ".json",
  ".xml",
  ".txt",
  ".pdf",
  ".svg",
  ".png",
  ".jpg",
  ".jpeg",
  ".webp",
  ".heic",
  ".heif",
  ".avif",
  ".gif",
  ".ico",
  ".woff2",
  ".map",
  ".webmanifest",
];

function hasStaticExtension(segment) {
  var lower = segment.toLowerCase();
  for (var i = 0; i < STATIC_FILE_EXTENSIONS.length; i++) {
    var ext = STATIC_FILE_EXTENSIONS[i];
    if (lower.length > ext.length && lower.lastIndexOf(ext) === lower.length - ext.length) {
      return true;
    }
  }
  return false;
}

function toCleanHtmlPath(uri) {
  if (uri.charAt(uri.length - 1) === "/") {
    return uri + "index.html";
  }
  var lastSlash = uri.lastIndexOf("/");
  var lastSegment = lastSlash >= 0 ? uri.slice(lastSlash + 1) : uri;
  if (!hasStaticExtension(lastSegment)) {
    return uri + "/index.html";
  }
  return uri;
}

var ROOT_DOMAIN = "__BIGBOI_ROOT_DOMAIN__";
var APEX_ORIGIN = ROOT_DOMAIN ? "https://" + ROOT_DOMAIN : "";
var WWW_HOST = ROOT_DOMAIN ? "www." + ROOT_DOMAIN : "";
var BLOGS_HOST = ROOT_DOMAIN ? "blogs." + ROOT_DOMAIN : "";
var DOCS_HOST = ROOT_DOMAIN ? "docs." + ROOT_DOMAIN : "";
var REFERENCE_HOST = ROOT_DOMAIN ? "reference." + ROOT_DOMAIN : "";

function shouldRedirectToApexFromSubdomain(host, uri) {
  if (!ROOT_DOMAIN) {
    return false;
  }

  if (host !== REFERENCE_HOST && host !== DOCS_HOST && host !== BLOGS_HOST) {
    return false;
  }

  if (matchesAnySegmentPrefix(uri, APEX_ONLY_PREFIXES)) {
    return true;
  }

  if (host === BLOGS_HOST) {
    return (
      matchesSegmentPrefix(uri, "/docs") ||
      matchesSegmentPrefix(uri, "/reference") ||
      matchesSegmentPrefix(uri, "/share-target")
    );
  }

  if (host === DOCS_HOST) {
    return (
      matchesSegmentPrefix(uri, "/blogs") ||
      matchesSegmentPrefix(uri, "/reference") ||
      matchesSegmentPrefix(uri, "/share-target")
    );
  }

  if (host === REFERENCE_HOST) {
    return matchesSegmentPrefix(uri, "/blogs") || matchesSegmentPrefix(uri, "/docs");
  }

  return false;
}

function rewriteSubdomainUri(host, uri) {
  if (!ROOT_DOMAIN) {
    return uri;
  }

  if (host === REFERENCE_HOST) {
    if (uri === "/share-target" || uri.indexOf("/share-target/") === 0) {
      return uri;
    }
    if (uri === "/") {
      return "/reference/";
    }
    if (uri.indexOf("/reference/") === 0 || uri === "/reference") {
      return uri;
    }
    return "/reference" + uri;
  }

  if (host === DOCS_HOST) {
    if (uri === "/") {
      return "/docs/";
    }
    if (uri.indexOf("/docs/") === 0 || uri === "/docs") {
      return uri;
    }
    return "/docs" + uri;
  }

  if (host === BLOGS_HOST) {
    if (uri === "/") {
      return "/blogs/";
    }
    if (uri.indexOf("/blogs/") === 0 || uri === "/blogs") {
      return uri;
    }
    return "/blogs" + uri;
  }

  return uri;
}

function handler(event) {
  var request = event.request;
  var hostHeader = request.headers && request.headers.host;
  var host =
    hostHeader && hostHeader.value ? hostHeader.value.toLowerCase().replace(/:(443|80)$/, "") : "";
  var uri = request.uri || "/";
  var query = formatQueryString(request.querystring);

  if (WWW_HOST && host === WWW_HOST) {
    return {
      statusCode: 301,
      statusDescription: "Moved Permanently",
      headers: {
        location: { value: APEX_ORIGIN + uri + query },
      },
    };
  }

  if (startsWithAny(uri, PASSTHROUGH_PREFIXES)) {
    return request;
  }

  var normalizedUri = normalizeLegacyAliases(uri);

  if (shouldRedirectToApexFromSubdomain(host, normalizedUri)) {
    return {
      statusCode: 302,
      statusDescription: "Found",
      headers: {
        location: { value: APEX_ORIGIN + normalizedUri + query },
      },
    };
  }

  var rewritten = rewriteSubdomainUri(host, normalizedUri);
  request.uri = toCleanHtmlPath(rewritten);
  return request;
}
