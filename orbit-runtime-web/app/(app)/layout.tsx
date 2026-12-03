import { SectionNavigation, Sidebar } from "@/components/ui/sidebar";
import { cookies } from "next/headers";
import { redirect } from "next/navigation";

const API = process.env.ORBIT_API_URL || "http://localhost:8080";

export default async function AppLayout({ children }: { children: React.ReactNode }) {
  const cookie = (await cookies()).toString();
  const response = await fetch(`${API}/api/auth/me`, { headers: { Cookie: cookie }, cache: "no-store" }).catch(() => null);
  if (!response?.ok) redirect("/login");
  const identity = await response.json() as { user: { name: string; email: string; role: string }; tenant: { name: string } };
  return (
    <div className="min-h-screen bg-bg md:flex">
      <Sidebar identity={identity} />
      <main className="min-w-0 flex-1 px-4 pb-12 pt-5 md:px-8 md:pt-7">
        <SectionNavigation />
        {children}
      </main>
    </div>
  );
}
