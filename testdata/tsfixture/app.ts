import { greet, UserService } from "./model";
export function run() {
  const svc = new UserService();
  const user = svc.getUser(1);
  return greet(user!);
}
