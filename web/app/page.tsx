import { Guest } from "../components/guest";
import type { Dish } from "../lib/model";

export const dynamic = "force-dynamic";

export default async function Page() {
  let menu: Dish[] | null = null;
  try {
    const url = process.env.GATEWAY_URL ?? "http://127.0.0.1:8080";
    const response = await fetch(url + "/v1/menu/dishes", { cache: "no-store", signal: AbortSignal.timeout(2200) });
    if (response.ok) menu = await response.json();
  } catch {
    // The guest page provides a retry when the API is still starting.
  }
  return <Guest initialMenu={menu} />;
}
