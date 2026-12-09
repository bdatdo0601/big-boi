var PASSTHROUGH_PREFIXES = [
  "/assets/",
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

function startsWithAny(uri, prefixes) {
  for (var i = 0; i < prefixes.length; i++) {
    if (uri.indexOf(prefixes[i]) === 0) {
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

function toCleanHtmlPath(uri) {
  if (uri.charAt(uri.length - 1) === "/") {
    return uri + "index.html";
  }
  var lastSlash = uri.lastIndexOf("/");
  var lastSegment = lastSlash >= 0 ? uri.slice(lastSlash + 1) : uri;
  if (lastSegment.indexOf(".") === -1) {
    return uri + "/index.html";
  }
  return uri;
}

function rewriteSubdomainUri(host, uri) {
  if (host === "reference.datbdo.com") {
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

  if (host === "docs.datbdo.com") {
    if (uri === "/") {
      return "/docs/";
    }
    if (uri.indexOf("/docs/") === 0 || uri === "/docs") {
      return uri;
    }
    return "/docs" + uri;
  }

  if (host === "blogs.datbdo.com") {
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
  var host = hostHeader && hostHeader.value ? hostHeader.value.toLowerCase() : "";
  var uri = request.uri || "/";

  if (host === "www.datbdo.com") {
    var query = formatQueryString(request.querystring);
    return {
      statusCode: 301,
      statusDescription: "Moved Permanently",
      headers: {
        location: { value: "https://datbdo.com" + uri + query },
      },
    };
  }

  if (startsWithAny(uri, PASSTHROUGH_PREFIXES)) {
    return request;
  }

  var rewritten = rewriteSubdomainUri(host, uri);
  request.uri = toCleanHtmlPath(rewritten);
  return request;
}
