import { Button, EmptyState } from "@forgen-team/ui";
import { useT } from "@/src/shared/i18n";
import { AppLink } from "@/src/shared/lib/AppLink";

export function NotFoundPage() {
  const t = useT();
  return <EmptyState title={t("app.not_found.title")} action={<Button asChild variant="primary"><AppLink to="/">{t("app.not_found.action")}</AppLink></Button>} />;
}
