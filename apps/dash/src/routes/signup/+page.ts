import { getAuthConfig } from "#lib/auth/session.js";
import type { PageLoad } from "./$types";

// Loaded before the page renders so an unclaimed station shows the setup
// panel straight away instead of flashing the form.
export const load: PageLoad = async () => ({ authConfig: await getAuthConfig() });
