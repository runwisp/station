// The entity a detail page shows ("#7 ci/manual-deploy", a runner id), for the
// browser tab. The root layout reads it in place of the section name and clears
// it on every navigation, so a page that doesn't set it falls back cleanly.
export const pageTitle = $state({ detail: "" });
