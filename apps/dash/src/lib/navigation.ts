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

    return groups
        .map((g) => ({
            ...g,
            items: g.items.filter((i) => {
                const req = i.requiredPermission;
                // Tasks and Runs list what scoped task grants cover.
                if (req === "tasks.read") return canSomeTasks(perms, req);
                return !req || can(perms, req);
            }),
        }))
        .filter((g) => g.items.length > 0);
}

// /profile has no sidebar entry (it lives in the user menu), so name it here.
// Pages outside the shell have no sidebar entry either, and create pages
// get their own name instead of their section's.
const routeTitles: Record<string, string> = {
    "/profile": "Profile",
    "/logs/search": "Log search",
    "/tasks/new": "New task",
    "/settings/notifications": "Notification delivery",
    "/runners/connect": "Connect runner",
    "/members/invite": "Invite member",
    "/roles/create": "New role",
    "/login": "Sign in",
    "/signup": "Sign up",
    "/signup/success": "Check your email",
    "/forgot-password": "Reset password",
    "/reset-password": "Reset password",
    "/verify-email": "Verify email",
    "/onboarding": "Create organization",
    "/forbidden": "No access",
};

// The page's name for the title bar: its own entry, else its sidebar section's.
export function sectionTitle(
    pathname: string,
    navigation: ReturnType<typeof makeNavigation>,
): string {
    return (
        routeTitles[pathname] ??
        navigation.flatMap((g) => g.items).find((i) => i.active)?.label ??
        ""
    );
}
