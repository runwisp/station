import { fetchMemberList } from "#lib/list-pages.js";
import { listLoad } from "#lib/list-load.js";
import { readTableQuery } from "#lib/table-state.js";
import type { PageLoad } from "./$types";

export const load: PageLoad = (event) =>
    listLoad(event, readTableQuery, fetchMemberList, "Failed to load members.", "members.read");
