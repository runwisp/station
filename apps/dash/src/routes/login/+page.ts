import { getAuthConfig } from "#lib/auth/session.js";
import type { PageLoad } from "./$types";

// Loaded before the page renders so the sign-up and reset links don't flicker.
export const load: PageLoad = async () => ({ authConfig: await getAuthConfig() });
