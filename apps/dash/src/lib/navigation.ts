import {
    Bell,
    BookOpen,
    CircleQuestionMark,
    Code,
    HardDrive,
    KeyRound,
    LayoutDashboard,
    ListTodo,
    Play,
    Server,
    Settings,
    ShieldCheck,
    Users,
} from "@lucide/svelte";
import { can, canSomeTasks } from "#lib/auth/permissions.js";

type NavItem = {
    label: string;
    href: string;
    icon: typeof Bell;
    active?: boolean;
    requiredPermission?: string;
};

// The sidebar's groups, with the items the user may open and the current one
// marked active.
export function makeNavigation(
    url: { pathname: string; searchParams: { get(name: string): string | null } },
    perms: string[],
    operator: boolean,
) {
    const pathname = url.pathname;
    // A run lives under its task's URL; opened from Runs it stays a Runs page.
    const runFromRuns =
        /^\/tasks\/[^/]+\/runs\//.test(pathname) && url.searchParams.get("from") === "runs";
    const groups: { label: string; items: NavItem[] }[] = [
        {
            label: "Operations",
            items: [
                {
                    label: "Overview",
                    href: "/",
                    icon: LayoutDashboard,
                    active: pathname === "/",
                },
                {
                    label: "Runners",
                    href: "/runners",
                    icon: Server,
                    active: pathname.startsWith("/runners"),
                    requiredPermission: "runners.read",
                },
                {
                    label: "Tasks & Services",
                    href: "/tasks",
                    icon: ListTodo,
                    active: pathname.startsWith("/tasks") && !runFromRuns,
                    requiredPermission: "tasks.read",
                },
                {
                    label: "Runs",
                    href: "/runs",
                    icon: Play,
                    active: pathname.startsWith("/runs") || runFromRuns,
                    requiredPermission: "tasks.read",
                },
                {
                    label: "Notifications",
                    href: "/notifications",
                    icon: Bell,
                    active: pathname.startsWith("/notifications"),
                    requiredPermission: "notifications.read",
                },
            ],
        },
        {
            label: "Organization",
            items: [
                {
                    label: "Members",
                    href: "/members",
                    icon: Users,
                    active: pathname.startsWith("/members"),
                    requiredPermission: "members.read",
                },
                {
                    label: "Roles",
                    href: "/roles",
                    icon: ShieldCheck,
                    active: pathname.startsWith("/roles"),
                    requiredPermission: "org.manage.roles",
                },
                {
                    label: "API tokens",
                    href: "/api-tokens",
                    icon: KeyRound,
                    active: pathname.startsWith("/api-tokens"),
                    requiredPermission: "org.manage.tokens",
                },
                {
                    label: "Settings",
                    href: "/settings",
                    icon: Settings,
                    active: pathname.startsWith("/settings"),
                    requiredPermission: "org.read",
                },
            ],
        },
        // The installation operator's page; nobody else gets the group.
        {
            label: "Installation",
            items: operator
                ? [
                      {
                          label: "Station",
                          href: "/station",
                          icon: HardDrive,
                          active: pathname.startsWith("/station"),
                      },
                  ]
                : [],
        },
        {
            label: "Help",
            items: [
                {
                    label: "Docs",
                    href: "/docs",
                    icon: BookOpen,
                    active: pathname.startsWith("/docs"),
                },
                {
                    label: "API reference",
                    href: "/api-docs/",
                    icon: Code,
                },
                {
                    label: "Help & support",
                    href: "https://github.com/runwisp/station/issues",
                    icon: CircleQuestionMark,
                },
            ],
        },
    ];

