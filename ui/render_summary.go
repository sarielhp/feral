package ui

import (
	"fmt"
	"io"
	"strings"

	"github.com/sarielhp/feral/app"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/terminal"

	"github.com/fatih/color"
)

// padOrTruncate pads or truncates string s to the given terminal width.
// The cell is one line of sender-controlled text (a subject can carry an
// encoded CR, a folder name is the server's), so it goes through
// email.SanitizeLine first: terminal.Cut would otherwise count escape
// bytes as cells as well as acting on them.
func padOrTruncate(s string, width int) string {
	s = strings.TrimSpace(email.SanitizeLine(s))
	head, _ := terminal.Cut(s, width)
	if terminal.Cells(head) > width { // one character wider than the column
		head = ""
	}
	return terminal.Pad(head, width)
}

// subjectCell is a subject column, tag included: email.BidiCell, cut to
// width in reading order and only then put in display order -- the sender
// columns draw through the same helper.
func subjectCell(subject string, width int) string {
	return email.BidiCell(subject, width)
}

// getCellStyle returns the terminal color style based on the email state and row parity.
func getCellStyle(state string, isEven bool) *color.Color {
	var style *color.Color
	switch state {
	case "blacklist":
		style = color.New(color.FgHiYellow, color.Bold, color.CrossedOut)
	case "political":
		style = color.RGB(255, 127, 127).Add(color.Bold)
	case "spam":
		style = color.New(color.FgHiYellow, color.Bold)
	case "id":
		style = color.New(color.FgHiBlack)
	case "folder":
		style = color.New(color.FgHiBlue)
	default:
		if !isEven {
			style = color.RGB(255, 255, 170)
		} else {
			style = color.New(color.FgWhite)
		}
	}
	return style
}

// summaryColumns is the width of each column in a message listing, and whether
// the folder column is present at all.
type summaryColumns struct {
	showFolders bool
	folder      int
	sender      int
	subject     int
	id          int
}

// summaryColumnsFor divides the terminal width between the columns, giving
// whatever is left to the subject.
func summaryColumnsFor(width int, showFolders bool) summaryColumns {
	cols := summaryColumns{showFolders: showFolders, folder: 15, sender: 20, id: 8}
	if width < 70 {
		cols.folder = 10
	}
	if width < 50 {
		cols.sender = 10
	}

	gaps := 3
	if !showFolders {
		cols.folder = 0
		gaps = 2
	}

	cols.subject = width - cols.folder - cols.sender - cols.id - gaps
	if cols.subject < 10 {
		cols.subject = 10
	}
	return cols
}

// summaryRowState names the styling state a message should be shown in, and the
// marker its subject carries.
func summaryRowState(eml email.Email) (state, subjectPrefix string) {
	switch {
	case eml.IsBlacklisted:
		return "blacklist", "[BLACKLIST] "
	case eml.IsPolitical:
		return "political", "[POLI] "
	case eml.IsSpam:
		return "spam", "[SPAM] "
	default:
		return "normal", ""
	}
}

// renderSummaryFolderCell returns the folder column including its trailing gap, or an
// empty string when the listing has no folder column.
func renderSummaryFolderCell(_ io.Writer, eml email.Email, folderMap map[email.ID]string, cols summaryColumns, isEven bool) string {
	if !cols.showFolders {
		return ""
	}
	name := folderMap[eml.ID]
	if name == "" {
		name = "(Unknown)"
	}
	return getCellStyle("folder", isEven).Sprint(padOrTruncate(name, cols.folder)) + " "
}

// renderSummaryRow formats one message as a line of the listing.
func renderSummaryRow(w io.Writer, eml email.Email, folderMap map[email.ID]string, cols summaryColumns, isEven, verbose bool) string {
	state, subjectPrefix := summaryRowState(eml)

	senderPlain := eml.SenderColumn(verbose)
	senderDisp := getCellStyle(state, isEven).Sprint(email.BidiCell(senderPlain, cols.sender))
	subjectDisp := getCellStyle(state, isEven).Sprint(subjectCell(subjectPrefix+eml.Subject, cols.subject))
	idDisp := getCellStyle("id", isEven).Sprint(padOrTruncate(string(email.ComputeShortID(eml.ID)), cols.id))

	return renderSummaryFolderCell(w, eml, folderMap, cols, isEven) + senderDisp + " " + subjectDisp + " " + idDisp
}

// summaryFooter is the closing rule, carrying the message count.
func summaryFooter(total, width int) string {
	countStr := fmt.Sprintf("==    %d messages ", total)
	if total == 1 {
		countStr = fmt.Sprintf("==    %d message ", total)
	}
	if len(countStr) < width {
		countStr += strings.Repeat("=", width-len(countStr))
	}
	return countStr
}

// FormatEmailsWithFolders prints a summary of emails along with their source
// folders.
//
// An empty folderMap drops the folder column rather than filling every row with
// "(Unknown)", and gives the space to the subject. Search results have no
// folder -- a server-side query returns message IDs and nothing about where
// they live -- and the folder is not why the user searched.
func FormatEmailsWithFolders(w io.Writer, title string, emails []email.Email, folderMap map[email.ID]string, config *cfg_g.Config) {
	width := terminal.Width()

	fmt.Fprintln(w, app.ColorBoldCyan.Sprint(title))
	fmt.Fprintln(w, app.ColorBoldCyan.Sprint(strings.Repeat("=", width)))

	cols := summaryColumnsFor(width, len(folderMap) > 0)
	for idx, eml := range emails {
		fmt.Fprintln(w, renderSummaryRow(w, eml, folderMap, cols, idx%2 == 0, config.Verbose))
	}

	fmt.Fprintln(w, app.ColorBoldCyan.Sprint(summaryFooter(len(emails), width)))
	fmt.Fprintln(w)
}
