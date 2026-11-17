export interface ApiToken {
    id: string;
    name: string;
    /** Last 6 characters of the token, "...xxxxxx". */
    hint: string;
    permissions: string[];
    createdAt: string;
    lastUsedAt?: string;
    /** Absent = never expires. */
    expiresAt?: string;
}

export interface ApiTokenInput {
    name: string;
    permissions: string[];
    /** 0 = never expires. */
    expiresInDays: number;
}
