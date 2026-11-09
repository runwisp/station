export type RoleId = string;

export interface Role {
  id: RoleId;
  orgId: string;
  name: string;
  description: string;
  permissions: string[];
  updatedAt: Date;
  /** Members holding this role. The server refuses to delete a role in use. */
  memberCount?: number;
  /** How many of memberCount are pending invites. */
  invitedCount?: number;
}

export type MemberRole = Pick<Role, "id" | "name" | "permissions"> & {
  description?: string;
};

export type RoleWithOptionalUpdatedAt = Omit<Role, "updatedAt"> & {
  updatedAt?: Date;
};
