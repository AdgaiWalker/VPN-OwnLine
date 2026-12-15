import type { ComponentChildren } from "preact";
import { useEffect, useRef } from "preact/hooks";
import { Icon } from "@ownline/ui-kit";
import type { IconName } from "@ownline/ui-kit";

export function Sheet({
  id,
  title,
  icon,
  open,
  onClose,
  children,
}: {
  id: string;
  title: string;
  icon: IconName;
  open: boolean;
  onClose: () => void;
  children: ComponentChildren;
}) {
  const ref = useRef<HTMLDialogElement>(null);

  useEffect(() => {
    const dlg = ref.current;
    if (!dlg) return;
    if (open) {
      if (!dlg.open) {
        if (typeof dlg.showModal === "function") dlg.showModal();
        else dlg.setAttribute("open", "");
      }
    } else if (dlg.open) {
      if (typeof dlg.close === "function") dlg.close();
      else dlg.removeAttribute("open");
    }
  }, [open]);

  if (!open) return null;

  return (
    <dialog
      ref={ref}
      id={id}
      class="sheet"
      aria-labelledby={`${id}-title`}
      onCancel={(e) => {
        e.preventDefault();
        onClose();
      }}
      onClick={(e) => {
        if (e.target === ref.current) onClose();
      }}
    >
      <div class="sheet-inner">
        <div class="sheet-head">
          <h2 class="sheet-title" id={`${id}-title`}>
            <Icon name={icon} size={17} />
            <span>{title}</span>
          </h2>
          <button class="sheet-close" type="button" aria-label="关闭" onClick={onClose}>
            <Icon name="x" size={14} />
          </button>
        </div>
        {children}
      </div>
    </dialog>
  );
}
