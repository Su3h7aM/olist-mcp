package components

import "github.com/a-h/templ"

// Dialogs keep the look of DatastarUI components/dialog on the native <dialog>
// element. Shown as a modal, it makes the rest of the page inert, takes focus,
// closes on Escape and gives focus back to the control that opened it, so the
// dashboard needs no script of its own for it. styles/theme.css stops the page
// behind it from scrolling.

// DialogClose closes the dialog around the element that runs it.
const DialogClose = "el.closest('dialog').close()"

// showModal turns a dialog that the server sent open into a modal one. A
// browser that cannot do it keeps the dialog open in the page.
const showModal = "el.showModal && (el.removeAttribute('open'), el.showModal())"

// DialogOpen shows the dialog with the ID.
func DialogOpen(id string) string { return "document.getElementById('" + id + "').showModal()" }

// ModalArgs is a dialog. Open shows it as soon as it is in the page, after
// OnShow ran. A click on the backdrop closes it.
type ModalArgs struct {
	ID          string
	LabelledBy  string
	DescribedBy string
	Class       string
	Open        bool
	OnShow      string
	Attributes  templ.Attributes
}

func (args ModalArgs) init() string {
	if args.OnShow == "" {
		return showModal
	}
	return args.OnShow + "; " + showModal
}
