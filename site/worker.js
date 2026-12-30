// One site, one name: modelgrimoire.com and the www names redirect to modelgrimoire.app.
const HOME = 'modelgrimoire.app';

export default {
  fetch(request, env) {
    const url = new URL(request.url);
    if (url.hostname === HOME) return env.ASSETS.fetch(request);
    return Response.redirect(`https://${HOME}${url.pathname}${url.search}`, 301);
  },
};
