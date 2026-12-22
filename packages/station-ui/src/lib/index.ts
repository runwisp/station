// Layout
export { default as Header } from "./components/Header.svelte";
export { default as TopSearch, type TopSearchItem } from "./components/TopSearch.svelte";
export { pageTrail, publishTrail, rememberPageUrl } from "./page-trail.svelte.js";
export { default as PageTabs } from "./components/PageTabs.svelte";
export { default as EntityDetailHeader } from "./components/EntityDetailHeader.svelte";
export { default as PageTitle } from "./components/PageTitle.svelte";
export { default as Sidebar } from "./components/Sidebar.svelte";
export { default as OrganizationSelect } from "./components/OrganizationSelect.svelte";
export { default as Wordmark } from "./components/Wordmark.svelte";
export { default as SectionHeading } from "./components/SectionHeading.svelte";
export { default as Eyebrow } from "./components/Eyebrow.svelte";

// Auth
export { default as Login } from "./components/Login.svelte";
export { default as SignUp } from "./components/SignUp.svelte";
export { default as ForgotPassword } from "./components/ForgotPassword.svelte";
export { default as EmailSent } from "./components/EmailSent.svelte";
export { default as SetupNeeded } from "./components/SetupNeeded.svelte";
export { default as EmailVerification } from "./components/EmailVerification.svelte";
export { default as Onboarding } from "./components/Onboarding.svelte";
export { default as AuthCard } from "./components/AuthCard.svelte";

// Members
export { default as MemberDetailPage } from "./components/members/MemberDetailPage.svelte";
export { default as MemberInvitePage } from "./components/members/MemberInvitePage.svelte";
export { default as MembersListPage } from "./components/members/MembersListPage.svelte";
export type { Role as MemberRole, Member } from "./components/members/utils.js";
export type { MemberEditFields } from "./components/members/member-detail-state.js";

// Roles
export { default as RoleEditor } from "./components/roles/RoleEditor.svelte";
export { default as RolesListPage } from "./components/roles/RolesListPage.svelte";
export type { GranularPreset, Role } from "./components/roles/utils.js";

// API tokens
export { default as ApiTokensPage } from "./components/api-tokens/ApiTokensPage.svelte";
export type { ApiToken, ApiTokenInput } from "./components/api-tokens/types.js";

// Runners
export { default as RunnerConnectWizard } from "./components/runners/RunnerConnectWizard.svelte";
export { default as RunnerDetailPage } from "./components/runners/RunnerDetailPage.svelte";
export { default as RunnersListPage } from "./components/runners/RunnersListPage.svelte";
export { tokenExpiryDays, tokenExpiryLabel } from "./components/runners/presence.js";
export type {
    Runner,
    RunnerCapabilities,
    RunnerConnection,
    RunnerLiveConnection,
    RunnerSystemStats,
    RunnerTask,
    RunnerTaskCounts,
    RunnerToken,
} from "./components/runners/types.js";

// Tasks
export { default as RunDetailPage } from "./components/tasks/RunDetailPage.svelte";
export {
    getStatusDisplay,
    getEndReasonText,
    TRIGGER_DISPLAY,
    MANUAL_TRIGGER_OFF,
} from "./components/tasks/status-display.js";
export type { StreamStatusState } from "./components/tasks/stream-state.js";
export { runNeverStarted, runTitleMark } from "./components/tasks/run-story.js";
export { default as TaskCreatePage } from "./components/tasks/TaskCreatePage.svelte";
export { default as TaskDetailPage } from "./components/tasks/TaskDetailPage.svelte";
export { default as RunsPage } from "./components/tasks/RunsPage.svelte";
export { default as TaskRef } from "./components/tasks/TaskRef.svelte";
export { default as TasksListPage } from "./components/tasks/TasksListPage.svelte";
export { foldTaskRows } from "./components/tasks/task-rows.js";
export { overrideLabel } from "./components/tasks/overrides.js";
export { RunnerDrafts } from "./components/tasks/runner-drafts.svelte.js";
export type { TaskEditFields } from "./components/tasks/task-detail-state.js";
export type {
    NewTask,
    RunnerScope,
    SecretPatch,
    SecretRef,
    Task,
    TaskCopy,
    TaskRow,
    TaskRunner,
    TaskRun,
    TaskSchedule,
    RunQuery,
    RunEvent,
    RunBulkOp,
    ServiceControlAction,
    ServiceStatus,
    TaskTrigger,
    TaskTriggerCondition,
} from "./components/tasks/types.js";

// Logs
export { default as OrgLogSearch } from "./components/logs/OrgLogSearch.svelte";
export { widenQuery } from "./components/logs/search-view.js";
export type {
    LogSearchLine,
    LogSearchRange,
    LogSearchResults,
    LogSearchRun,
    LogSearchSource,
    LogSearchSourceKind,
    OrgLogSearchFilters,
} from "./components/logs/types.js";

// Utils
export { CursorPages, type CursorPage } from "./utils/cursor-pages.svelte.js";
export { savedPageSize } from "./utils/page-size.js";
export { UnsavedEditController } from "./utils/unsaved-edit-controller.svelte.js";
export { default as CursorPager, pagerVisible } from "./components/crud/CursorPager.svelte";
export { default as CrudToolbar } from "./components/crud/CrudToolbar.svelte";
export type { RunHealth } from "./utils/run-health.js";
