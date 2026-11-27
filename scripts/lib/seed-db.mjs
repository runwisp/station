// seed-db.mjs: shared helpers for the scripts that fabricate execution history
// straight into a station's org tables (dev-seed.mjs, readme-screenshot.ts).
// Runs under bun for Bun.SQL.

import crypto from "node:crypto";
import { SQL } from "bun";

const CROCK = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"; // Crockford base32

// Time-sortable id: 48-bit ms timestamp + 80 random bits, base32. Lexical
// order == time order, so the read-path `ORDER BY id DESC` yields newest-first.
export function ulid(tsMs) {
  let t = tsMs;
  const out = new Array(10);
  for (let i = 9; i >= 0; i--) {
    out[i] = CROCK[t % 32];
    t = Math.floor(t / 32);
  }
  const rnd = crypto.randomBytes(16);
  let tail = "";
  for (let i = 0; i < 16; i++) tail += CROCK[rnd[i] % 32];
  return out.join("") + tail;
}

// Small seeded PRNG (mulberry32) so regenerations keep a stable-ish spread.
export function mulberry32(a) {
  return function () {
    a |= 0;
    a = (a + 0x6d2b79f5) | 0;
    let t = Math.imul(a ^ (a >>> 15), 1 | a);
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

// openStationDb connects to the station's database (its RUNWISP_DATABASE_URL).
export function openStationDb(databaseUrl) {
  if (!databaseUrl) throw new Error("RUNWISP_DATABASE_URL is not set");
  return new SQL(databaseUrl);
}

// replaceExecutions swaps an org's execution history for rows, then continues
// each task's numbering after them.
export async function replaceExecutions(sql, orgId, rows) {
  await sql.begin(async (tx) => {
    await tx`SET LOCAL search_path = org`;
    await tx`DELETE FROM executions WHERE org_id = ${orgId}`;
    await tx`INSERT INTO executions ${tx(rows)}`;
    await tx`UPDATE tasks SET execution_counter =
      (SELECT count(*) FROM executions
       WHERE executions.org_id = tasks.org_id AND executions.task_id = tasks.id)
      WHERE tasks.org_id = ${orgId}`;
  });
}
