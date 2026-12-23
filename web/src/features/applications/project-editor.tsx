import { zodResolver } from "@hookform/resolvers/zod";
import { FormDialog } from "@luminyra/console/form-dialog";
import { FormField } from "@luminyra/console/form-field";
import { useResetOn } from "@luminyra/console/lib/use-reset-on";
import { Input } from "@luminyra/console/ui/input";
import { useForm } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";

import { useSession } from "@/context/session";
import { api, enc, type Project } from "@/lib/api";
import { required } from "@/lib/schemas";

const schema = z.object({ name: required, description: z.string().trim(), ward_organization_id: z.string().trim() });

type Values = z.input<typeof schema>;

const values = (p?: Project): Values => ({ name: p?.name ?? "", description: p?.description ?? "", ward_organization_id: p?.ward_organization_id ?? "" });

// ProjectEditor adds a project, or edits one's name, description and the
// ward organization it stands for.
export function ProjectEditor({ editing, onClose }: { editing: Project | "new" | null; onClose: () => void }) {
  const { t } = useTranslation();
  const { ward } = useSession();
  const project = editing === "new" || !editing ? undefined : editing;
  const form = useForm({ resolver: zodResolver(schema), defaultValues: values() });
  useResetOn(editing, (e) => e && form.reset(values(e === "new" ? undefined : e)));
  return (
    <FormDialog
      form={form}
      open={editing !== null}
      onOpenChange={(next) => !next && onClose()}
      title={project ? t("common.editTitle", { name: project.name }) : t("applications.addProject")}
      onSubmit={(v) => (project ? api.patch(`/weir/v1/admin/projects/${enc(project.id)}`, v) : api.post("/weir/v1/admin/projects", v))}
    >
      <FormField control={form.control} name="name" label={t("common.name")}>
        {(field) => <Input {...field} />}
      </FormField>
      <FormField control={form.control} name="description" label={t("common.description")}>
        {(field) => <Input {...field} />}
      </FormField>
      {(ward || project?.ward_organization_id) && (
        <FormField control={form.control} name="ward_organization_id" label={t("applications.wardOrganization")} description={t("applications.wardOrganizationHint")}>
          {(field) => <Input {...field} className="font-mono" spellCheck={false} />}
        </FormField>
      )}
    </FormDialog>
  );
}
