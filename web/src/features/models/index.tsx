import { zodResolver } from "@hookform/resolvers/zod";
import { PageHeader } from "@luminyra/console/page-header";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@luminyra/console/ui/tabs";
import { getRouteApi } from "@tanstack/react-router";
import { useState } from "react";
import { useForm } from "react-hook-form";
import { useTranslation } from "react-i18next";

import type { Model } from "@/lib/api";

import { CatalogSync } from "./catalog-sync";
import { KnownModels } from "./known-models";
import { ModelEditor, modelSchema, modelValues } from "./model-editor";
import { YourModels } from "./your-models";

const page = getRouteApi("/admin/models");

// Models shows the models weir knows with the prices it charges, and the
// prices of your own that win over them.
export function Models() {
  const { t } = useTranslation();
  const { tab = "known" } = page.useSearch();
  const navigate = page.useNavigate();
  const [editing, setEditing] = useState<Model | null>(null);
  const form = useForm({ resolver: zodResolver(modelSchema), defaultValues: modelValues() });
  const edit = (m: Model) => {
    form.reset(modelValues(m));
    setEditing(m);
  };
  return (
    <>
      <PageHeader title={t("nav.pages.models")} description={t("models.description")} actions={<CatalogSync />} />
      <Tabs value={tab} onValueChange={(v) => void navigate({ search: { tab: v === "yours" ? "yours" : undefined }, replace: true })}>
        <TabsList className="mb-4">
          <TabsTrigger value="known">{t("models.known")}</TabsTrigger>
          <TabsTrigger value="yours">{t("models.yours")}</TabsTrigger>
        </TabsList>
        <TabsContent value="known">
          <KnownModels
            onOverride={(m) => {
              edit(m);
              void navigate({ search: { tab: "yours" }, replace: true });
            }}
          />
        </TabsContent>
        <TabsContent value="yours">
          <YourModels onEdit={edit} />
        </TabsContent>
      </Tabs>
      <ModelEditor form={form} model={editing} onClose={() => setEditing(null)} />
    </>
  );
}
