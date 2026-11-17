import { error } from "@sveltejs/kit";
import { docPages } from "#lib/docs.js";
import type { PageLoad } from "./$types";

export const load: PageLoad = ({ params }) => {
    const doc = docPages.find((p) => p.slug === (params.slug ?? "overview"));
    if (!doc) error(404, "No such page");
    return { doc };
};
