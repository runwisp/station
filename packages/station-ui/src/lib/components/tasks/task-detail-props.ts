import type { ComponentProps, Snippet } from "svelte";
import type RunHistory from "./RunHistory.svelte";
import type { FetchLogsFn } from "@runwisp/ui/log-console/types.js";
import type { RunHealth } from "../../utils/run-health.js";
import type {
    RunnerScope,
    Task,
    TaskRunner,
    TaskRun,
    TaskSchedule,
    TaskTrigger,
    ServiceStatus,
    ServiceControlAction,
    SecretPatch,
} from "./types.js";

/** The task form as the page saves it: the task, its schedules and its secrets' changes. */
export type EditedTask = Task & { taskSchedules: TaskSchedule[]; secretPatch?: SecretPatch };

/** TaskDetailPage's props. */
export type TaskDetailPageProps = {
    task: Task;
    runners: TaskRunner[];
    /** The Runs tab's list. */
    runHistory: ComponentProps<typeof RunHistory>;
    schedules?: TaskSchedule[];
    /**
     * Write actions; omit for read-only members to hide their controls.
     * Without onSave the editors are read-only: no drafts, no leave guard.
     */
    onSave?: (
        edited: EditedTask,
        /** The task as the form loaded it: what edited is a change to. */
        saved: EditedTask,
        /** The task as saved; undefined when it was saved but couldn't be read back. */
    ) => Promise<{ task: Task; schedules: TaskSchedule[] } | undefined>;
    /**
     * On a task on several runners, saves each listed runner's drafts
     * (runnerScope.drafts) in place of onSave.
     */
    onSaveRunners?: (runnerIds: string[]) => Promise<void>;
    /** inputValues: the parameters set in the Run now form, absent for the defaults. */
    onRunNow?: (task: Task, inputValues?: Record<string, string>) => Promise<void>;
    /** May set parameter values (tasks.run.inputs); otherwise Run now takes the defaults. */
    canChooseInputs?: boolean;
    onDelete?: (id: string) => Promise<void>;
    /** Opens New task as a copy of the task. */
    onDuplicate?: () => void;
    onRunClick?: (run: TaskRun) => void;
    /** A run's page; links each service instance to its run. */
    runHref?: (runId: string) => string;
    liveRun?: TaskRun | null;
    liveFetchLogs?: FetchLogsFn;
    /** Latest service supervisor snapshot (services only); null when none on hand. */
    serviceStatus?: ServiceStatus | null;
    serviceStatusAvailable?: boolean;
    /** Fire a start/stop/restart; resolves to whether the runner took delivery. */
    onServiceControl?: (action: ServiceControlAction) => Promise<boolean>;
    /** The service actions the viewer may fire; all by default. */
    serviceControlActions?: ServiceControlAction[];
    /** Force a status re-fetch. */
    onRefreshServiceStatus?: () => void;
    /**
     * Reset overridden fields of a runwisp.toml task to their TOML value
     * (empty array = all). Enables the reset controls; omit to hide them.
     */
    onClearOverrides?: (fields: string[]) => Promise<void>;
    /** Enable or disable the task right away; omit to hide the action. */
    onSetEnabled?: (enabled: boolean) => Promise<void>;
    /** Trigger chains fired by this task; shown with onTriggersChange. */
    triggers?: TaskTrigger[];
    /** name is what the picker shows: runner/task, since names repeat across runners. */
    triggerTargets?: { id: string; name: string }[];
    /** Searches the org's tasks for the trigger picker; answers through triggerTargets. */
    onSearchTriggerTargets?: (query: string) => void;
    onTriggersChange?: (triggers: TaskTrigger[]) => Promise<void>;
    /** Tab to open on (from the URL); falls back to the default for the task. */
    initialTab?: string;
    /** Called on every tab switch, so the page can keep it in the URL. */
    onTabChange?: (tabId: string) => void;
    /** The Notifications tab's content; no tab without it. */
    notifications?: Snippet;
    /** How the task's runs went lately, a line under the header. */
    health?: RunHealth | null;
    /** The Changes tab's content (who changed the task lately); no tab without it. */
    changes?: Snippet;
    /** The Resources tab's content (what the task uses of CPU and memory); no tab without it. */
    resources?: Snippet;
    /** Why runs won't get the task's secrets (an old daemon); shown under its variables. */
    secretsBlockedReason?: string;
    /** The task's runners, for the runner picker; the picked ones are the page's scope. */
    runnerScope?: RunnerScope;
};
