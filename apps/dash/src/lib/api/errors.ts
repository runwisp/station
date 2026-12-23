import { alreadyReported } from "@runwisp/station-common";
import { toast } from "@runwisp/ui/utils/toast.svelte.js";
import type { components } from "./schema";

type ApiErrorModel = components["schemas"]["ErrorModel"];
type ApiErrorDetail = components["schemas"]["ErrorDetail"];

export class ApiError extends Error {
    readonly status: number;
    readonly title: string;
    readonly detail: string;
    readonly fieldErrors: ApiErrorDetail[];
    /** The client interceptor already toasted this (5xx, 401/403); read by alreadyReported. */
    readonly reported: boolean;

    constructor(status: number, model: ApiErrorModel | undefined) {
        const title = model?.title ?? "Request failed";
        const detail = model?.detail ?? title;
        super(detail);
        this.name = "ApiError";
        this.status = model?.status ?? status;
        this.title = title;
        this.detail = detail;
        this.fieldErrors = model?.errors ?? [];
        this.reported = this.status >= 500 || this.status === 401 || this.status === 403;
    }
}

type ApiResult<T> = {
    data?: T;
    error?: ApiErrorModel;
    response: Response;
};

// unwrap returns data on a 2xx response, throws ApiError otherwise. Both
// JSON-bodied and No-Content responses are 2xx; for the latter `data` is
// undefined and that is fine; call sites that don't read the result use
// `unwrapVoid` for clarity.
export function unwrap<T>(res: ApiResult<T>): T {
    if (!res.response.ok) {
        throw new ApiError(res.response.status, res.error);
    }
    return res.data as T;
}

// unwrapVoid is unwrap restricted to endpoints that never return a body
// (logout, forgot-password, reset-password, verify-email).
export function unwrapVoid(res: ApiResult<unknown>): void {
    if (!res.response.ok) {
        throw new ApiError(res.response.status, res.error);
    }
}

// NetworkError is what a request rejects with when the server can't be
// reached. The client interceptor has already toasted it.
export class NetworkError extends Error {
    readonly reported = true;

    constructor(cause: unknown) {
        super("Cannot reach the server. Check your connection.", { cause });
        this.name = "NetworkError";
    }
}

// errorMessage extracts a user-facing string from a thrown error, falling
// back to a friendly default for non-ApiError values. A 422 names the first
// field that failed, since "Validation failed" alone says nothing.
export function errorMessage(err: unknown, fallback = "An unexpected error occurred."): string {
    if (err instanceof NetworkError) return err.message;
    if (!(err instanceof ApiError) || !err.detail) return fallback;
    const field = err.fieldErrors[0];
    if (!field?.message) return err.detail;
    const where = field.location?.replace(/^body\./, "");
    const detail = err.detail.replace(/\.$/, "");
    return where ? `${detail}: ${where} ${field.message}.` : `${detail}: ${field.message}.`;
}

/** Why a detail page didn't load; notFound when what it is about doesn't exist. */
export type LoadFailure = { message: string; notFound: boolean };

export function loadFailure(err: unknown, fallback: string): LoadFailure {
    return err instanceof ApiError && err.status === 404
        ? { message: "It may have been deleted.", notFound: true }
        : { message: errorMessage(err, fallback), notFound: false };
}

// toastError reports a failed action or page load: "<message> <why>", unless
// the client interceptor already toasted it (401/403, 5xx, unreachable
// server). Use this instead of toast.error(errorMessage(err)).
export function toastError(err: unknown, message: string): void {
    console.error(message, err);
    if (alreadyReported(err)) return;
    toast.error(err instanceof ApiError ? `${message} ${errorMessage(err)}` : message);
}
