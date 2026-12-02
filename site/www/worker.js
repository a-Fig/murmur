// Sends www.murmur.afig.dev to murmur.afig.dev, keeping the path and query (#1449). It's a Worker of
// its own because the site's Worker serves most paths from its static files before its code runs, so
// it can't redirect them; and as a Worker custom domain the name gets its own certificate, which the
// zone's free one (afig.dev and *.afig.dev) doesn't cover.
export default {
  fetch(request) {
    const url = new URL(request.url);
    url.protocol = 'https:';
    url.hostname = 'murmur.afig.dev';
    url.port = '';
    return Response.redirect(url.href, 301);
  },
};
