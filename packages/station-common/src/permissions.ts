export const DEFAULT_ORG_ROLES = [
  {
    name: "Owner",
    description: "Full access to all resources",
    permissions: ["*"],
  },
  {
    name: "Developer",
    description: "Sees everything; creates and edits tasks, runners and check-ins",
    permissions: ["*.read", "tasks.*", "runners.*", "checkins.*"],
  },
  {
    name: "Operator",
    description:
      "Sees everything; starts, stops and restarts runs and services",
    permissions: [
      "*.read",
      "tasks.run.start",
      "tasks.run.inputs",
      "tasks.run.stop",
      "tasks.run.restart",
    ],
  },
  {
    name: "Viewer",
    description: "Sees everything, changes nothing",
    permissions: ["*.read"],
  },
] as const;

// Mirrors apps/backend/internal/rbac/permissions.go. IDs are a hierarchy: a
// grant covers every ID below it ("tasks.run" covers "tasks.run.stop"), so
// the PARENT_LABELS nodes are grants too. Routes always require a leaf.
export const SYSTEM_PERMISSIONS = [
  {
    id: "org.read",
    label: "View organization settings",
    group: "Organization",
  },
  {
    id: "org.manage.settings",
    label: "Change organization settings",
    group: "Organization",
  },
  {
    id: "org.manage.roles",
    label: "Create, edit and delete roles",
    group: "Organization",
  },
  {
    id: "org.manage.tokens",
    label: "Create and revoke API tokens",
    group: "Organization",
  },
  {
    id: "org.manage.audit",
    label: "Read and export the audit log",
    group: "Organization",
  },
  { id: "members.read", label: "View members and roles", group: "Members" },
  { id: "members.manage.invite", label: "Invite members", group: "Members" },
  {
    id: "members.manage.edit",
    label: "Change members' roles and permissions",
    group: "Members",
  },
  {
    id: "members.manage.remove",
    label: "Remove members and cancel invites",
    group: "Members",
  },
  { id: "tasks.read", label: "View tasks and runs", group: "Tasks" },
  { id: "tasks.manage.create", label: "Create tasks", group: "Tasks" },
  { id: "tasks.manage.edit", label: "Edit tasks", group: "Tasks" },
  { id: "tasks.manage.delete", label: "Delete tasks", group: "Tasks" },
  { id: "tasks.run.start", label: "Start runs and services", group: "Runs" },
  { id: "tasks.run.inputs", label: "Choose input values", group: "Runs" },
  { id: "tasks.run.stop", label: "Stop runs and services", group: "Runs" },
  { id: "tasks.run.restart", label: "Restart services", group: "Runs" },
  { id: "tasks.run.delete", label: "Delete and restore runs", group: "Runs" },
  { id: "logs.read", label: "View logs", group: "Logs" },
  { id: "runners.read", label: "View runners", group: "Runners" },
  { id: "runners.manage.create", label: "Create runners", group: "Runners" },
  { id: "runners.manage.edit", label: "Edit runners", group: "Runners" },
  { id: "runners.manage.delete", label: "Delete runners", group: "Runners" },
  {
    id: "runners.manage.tokens",
    label: "Create and revoke runner tokens",
    group: "Runners",
  },
  { id: "runners.manage.restart", label: "Restart daemons", group: "Runners" },
  { id: "runners.manage.upgrade", label: "Upgrade daemons", group: "Runners" },
  { id: "checkins.read", label: "View check-ins", group: "Check-ins" },
  {
    id: "checkins.manage.edit",
    label: "Set up, edit and disable check-ins",
    group: "Check-ins",
  },
  {
    id: "checkins.manage.delete",
    label: "Delete check-ins",
    group: "Check-ins",
  },
  {
    id: "checkins.manage.key",
    label: "Rotate the ping key",
    group: "Check-ins",
  },
  {
    id: "notifications.read",
    label: "View notifications",
    group: "Notifications",
  },
  {
    id: "notifications.manage.channels",
    label: "Manage notification channels",
    group: "Notifications",
  },
  {
    id: "notifications.manage.rules",
    label: "Manage routing rules",
    group: "Notifications",
  },
];

export const PARENT_LABELS: Record<string, string> = {
  "org.manage": "Manage organization",
  "members.manage": "Manage members",
  "tasks.manage": "Manage tasks",
  "tasks.run": "Control runs",
  "runners.manage": "Manage runners",
  "checkins.manage": "Manage check-ins",
  "notifications.manage": "Manage notifications",
};

// A grant matches itself, everything below it ("tasks.run" matches
// "tasks.run.stop"), and the "x.*" / "*.verb" wildcards.
export function matchPermission(pattern: string, perm: string): boolean {
  if (pattern === "*" || pattern === perm) return true;
  if (perm.startsWith(pattern + ".")) return true;
  if (pattern.endsWith(".*")) {
    return perm.startsWith(pattern.slice(0, -1));
  }
  if (pattern.startsWith("*.")) {
    return perm.endsWith(pattern.slice(1));
  }
  return false;
}

export function can(granted: readonly string[], required: string): boolean {
  for (const g of granted) {
    if (matchPermission(g, required)) return true;
  }
  return false;
}

// Whether granted holds a "tasks.verb" permission globally or scoped to some
// tasks ("tasks.[id].verb") or runners ("runners.[id].tasks.verb"). The
// org-wide task and run lists then show what the grants cover.
export function canSomeTasks(
  granted: readonly string[],
  required: string,
): boolean {
  if (can(granted, required)) return true;
  return granted.some((g) => {
    const m = /^(?:tasks\.\[[^\]]+\]|runners\.\[[^\]]+\]\.tasks)\.(.+)$/.exec(
      g,
    );
    return m !== null && matchPermission("tasks." + m[1], required);
  });
}

// scoped puts a resource id into a "group.verb" permission: "group.[id].verb".
function scoped(required: string, id: string): string {
  const dot = required.indexOf(".");
  return `${required.slice(0, dot)}.[${id}]${required.slice(dot)}`;
}

// Whether granted holds a "tasks.verb" (or "logs.verb") permission on one
// task: globally, through "tasks.[taskId].verb", or through
// "runners.[runnerId].tasks.verb". Mirrors the backend's middleware.Permitted.
export function canTask(
  granted: readonly string[],
  required: string,
  taskId?: string,
  runnerId?: string,
): boolean {
  return (
    can(granted, required) ||
    (!!taskId && can(granted, scoped(required, taskId))) ||
    (!!runnerId &&
      required.startsWith("tasks.") &&
      can(granted, `runners.[${runnerId}].${required}`))
  );
}

// Whether granted holds a "runners.verb" permission on one runner: globally
// or through "runners.[runnerId].verb".
export function canRunner(
  granted: readonly string[],
  required: string,
  runnerId?: string,
): boolean {
  return (
    can(granted, required) ||
    (!!runnerId && can(granted, scoped(required, runnerId)))
  );
}

// Whether granted holds a "runners.verb" permission globally or on some
// runner. A list then offers the action; the station refuses other runners.
export function canSomeRunners(
  granted: readonly string[],
  required: string,
): boolean {
  if (can(granted, required)) return true;
  return granted.some((g) => {
    const m = /^runners\.\[[^\]]+\]\.(.+)$/.exec(g);
    return m !== null && matchPermission("runners." + m[1], required);
  });
}

// permissionLabel names a permission in words: a known one by its label (the
// label already names its group), a wildcard by what it covers.
export function permissionLabel(id: string): string {
  if (id === "*") return "Full access";
  const found = SYSTEM_PERMISSIONS.find((p) => p.id === id);
  if (found) return found.label;
  const parent = PARENT_LABELS[id.replace(/\.\*$/, "")];
  if (parent) return parent;
  if (id.endsWith(".*")) {
    const prefix = id.slice(0, -1);
    const group = SYSTEM_PERMISSIONS.find((p) =>
      p.id.startsWith(prefix),
    )?.group;
    if (group) return `All ${group.toLowerCase()} permissions`;
  }
  if (id.startsWith("*.")) {
    if (id === "*.read") return "View everything";
  }
  return id;
}

export type Permission = (typeof SYSTEM_PERMISSIONS)[number];

export function groupPermissions(permissions: typeof SYSTEM_PERMISSIONS) {
  const groups: Record<string, typeof SYSTEM_PERMISSIONS> = {};
  for (const p of permissions) {
    (groups[p.group] ??= []).push(p);
  }
  return groups;
}
