export interface User { id: number; name?: string }
export class UserService {
  private cache = new Map<number, User>();
  getUser(id: number): User | undefined { return this.cache.get(id); }
}
export const VERSION: string = "1.0";
export function greet(u: User): string { return "hi " + u.name; }
export type ID = number | string;
