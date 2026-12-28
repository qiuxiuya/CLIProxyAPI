import { useEffect, useRef, useState } from 'react';
import { IconChevronDown } from './icons';
import styles from './AddMenuButton.module.scss';

export interface AddMenuItem {
  id: string;
  label: string;
  icon?: string;
  description?: string;
  onSelect: () => void;
  disabled?: boolean;
}

interface AddMenuButtonProps {
  label: string;
  items: AddMenuItem[];
  disabled?: boolean;
  className?: string;
}

export function AddMenuButton({
  label,
  items,
  disabled = false,
  className,
}: AddMenuButtonProps) {
  const [open, setOpen] = useState(false);
  const wrapperRef = useRef<HTMLDivElement | null>(null);

  useEffect(() => {
    if (!open) return;

    const handlePointerDown = (event: MouseEvent) => {
      const target = event.target as Node;
      if (wrapperRef.current && !wrapperRef.current.contains(target)) {
        setOpen(false);
      }
    };
    const handleKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') {
        setOpen(false);
      }
    };

    document.addEventListener('mousedown', handlePointerDown);
    document.addEventListener('keydown', handleKeyDown);
    return () => {
      document.removeEventListener('mousedown', handlePointerDown);
      document.removeEventListener('keydown', handleKeyDown);
    };
  }, [open]);

  const isOpen = open && !disabled;

  return (
    <div
      className={className ? `${styles.addMenu} ${className}` : styles.addMenu}
      ref={wrapperRef}
    >
      <button
        type="button"
        className={`btn btn-primary btn-sm ${styles.addMenuButton}`}
        onClick={() => setOpen((prev) => !prev)}
        disabled={disabled}
        aria-haspopup="menu"
        aria-expanded={isOpen}
      >
        <span>{label}</span>
        <IconChevronDown
          size={14}
          className={`${styles.addMenuChevron} ${isOpen ? styles.addMenuChevronOpen : ''}`}
        />
      </button>
      {isOpen && (
        <div className={styles.addMenuList} role="menu">
          {items.map((item) => (
            <button
              key={item.id}
              type="button"
              role="menuitem"
              className={styles.addMenuItem}
              disabled={item.disabled}
              onClick={() => {
                setOpen(false);
                item.onSelect();
              }}
            >
              {item.icon && (
                <span className={styles.addMenuItemIconWrap}>
                  <img src={item.icon} alt="" className={styles.addMenuItemIcon} />
                </span>
              )}
              <span className={styles.addMenuItemLabel}>{item.label}</span>
            </button>
          ))}
        </div>
      )}
    </div>
  );
}
