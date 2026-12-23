import { fetchRunList } from "#lib/list-pages.js";
import { listLoad } from "#lib/list-load.js";
import { readRunQuery } from "#lib/run-query.js";
import type { PageLoad } from "./$types";

export const load: PageLoad = (event) =>
    listLoad(event, readRunQuery, fetchRunList, "Failed to load runs.");
