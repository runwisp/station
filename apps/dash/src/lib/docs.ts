// The user-facing pages of the repo's docs/ folder, compiled into the
// dashboard and served at /docs/<slug>. The markdown stays in docs/ so GitHub
// renders the same files.
import { Marked, type Tokens } from "marked";
import overview from "../../../../docs/README.md?raw";
import runners from "../../../../docs/runners.md?raw";
import tasks from "../../../../docs/tasks.md?raw";
import schedules from "../../../../docs/schedules.md?raw";
import services from "../../../../docs/services.md?raw";
import runs from "../../../../docs/runs.md?raw";
import logSearch from "../../../../docs/log-search.md?raw";
import notifications from "../../../../docs/notifications.md?raw";
import access from "../../../../docs/access.md?raw";
import api from "../../../../docs/api.md?raw";
import administration from "../../../../docs/administration.md?raw";
import signIn from "../../../../docs/sign-in.md?raw";
import reverseProxy from "../../../../docs/reverse-proxy.md?raw";
import backups from "../../../../docs/backups.md?raw";
import monitoring from "../../../../docs/monitoring.md?raw";
import configuration from "../../../../docs/configuration.md?raw";
import troubleshooting from "../../../../docs/troubleshooting.md?raw";
import license from "../../../../LICENSE?raw";

export interface DocPage {
    slug: string;
    title: string;
    file: string;
    source: string;
    /** Plain text, shown as is (the license). */
    plain?: boolean;
}

export interface DocSection {
    title: string;
    pages: DocPage[];
}

export const docSections: DocSection[] = [
    {
        title: "Using Station",
        pages: [
            { slug: "overview", title: "Overview", file: "README.md", source: overview },
            { slug: "runners", title: "Runners and daemons", file: "runners.md", source: runners },
            { slug: "tasks", title: "Tasks", file: "tasks.md", source: tasks },
            {
                slug: "schedules",
                title: "Schedules and triggers",
                file: "schedules.md",
                source: schedules,
            },
            { slug: "services", title: "Services", file: "services.md", source: services },
            { slug: "runs", title: "Runs and logs", file: "runs.md", source: runs },
            { slug: "log-search", title: "Log search", file: "log-search.md", source: logSearch },
            {
                slug: "notifications",
                title: "Notifications",
                file: "notifications.md",
                source: notifications,
            },
            { slug: "access", title: "Members and access", file: "access.md", source: access },
            { slug: "api", title: "REST API", file: "api.md", source: api },
        ],
    },
    {
        title: "Running a station",
        pages: [
            {
                slug: "administration",
                title: "Administration",
                file: "administration.md",
                source: administration,
            },
            {
                slug: "sign-in",
                title: "Email and single sign-on",
                file: "sign-in.md",
                source: signIn,
            },
            {
                slug: "reverse-proxy",
                title: "Reverse proxy",
                file: "reverse-proxy.md",
                source: reverseProxy,
            },
            { slug: "backups", title: "Backups and upgrades", file: "backups.md", source: backups },
            { slug: "monitoring", title: "Monitoring", file: "monitoring.md", source: monitoring },
            {
                slug: "configuration",
                title: "Configuration",
                file: "configuration.md",
                source: configuration,
            },
            {
                slug: "troubleshooting",
                title: "Troubleshooting",
                file: "troubleshooting.md",
                source: troubleshooting,
            },
            { slug: "license", title: "License", file: "LICENSE", source: license, plain: true },
        ],
    },
];

export const docPages: DocPage[] = docSections.flatMap((s) => s.pages);

// Diagrams in docs/images/, inlined so the page's CSS can recolour them for
// the dashboard's theme (GitHub shows the same files as plain images).
const images = import.meta.glob<string>("../../../../docs/images/*.svg", {
    query: "?raw",
    import: "default",
    eager: true,
});

const repoBlob = "https://github.com/runwisp/station/blob/main/";

/** GitHub's heading anchor, so links written for GitHub land here too. */
export function headingId(text: string): string {
    return text
        .toLowerCase()
        .replace(/<[^>]+>/g, "")
        .replace(/[^\w\- ]/g, "")
        .replace(/ /g, "-");
}

