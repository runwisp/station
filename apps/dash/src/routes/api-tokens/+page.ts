import { redirect } from "@sveltejs/kit";
import type { PageLoad } from "./$types";

// The page moved under Settings; old links and bookmarks land there.
export const load: PageLoad = ({ url }) => redirect(308, `/settings/api-tokens${url.search}`);
