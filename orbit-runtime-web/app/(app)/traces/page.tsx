import { redirect } from "next/navigation";

export default function LegacyTracesPage() {
  redirect("/agents?tab=traces");
}
