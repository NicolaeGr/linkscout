package main

import (
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/charmbracelet/bubbles/list"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

type FileKey struct {
	Dev uint64
	Ino uint64
}

type FileInfo struct {
	Path string
	Size int64
}

type item struct {
	title       string
	description string
	path        string
	isDir       bool
}

func (i item) Title() string       { return i.title }
func (i item) Description() string { return i.description }
func (i item) FilterValue() string { return i.title }

type dirHistory struct {
	dirPath     string
	cursorIndex int
}

type appState int

const (
	stateExploring appState = iota
	stateConfirmQuit
)

// Global Configuration Flags
var (
	srcPathA       string
	srcPathB       string
	filterTypes    []string
	symlinkOnlyMode bool
)

// Lipgloss color schemes
var (
	titleStyle        = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#00FFCC"))
	dirStyle          = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#50FA7B"))
	fileStyle         = lipgloss.NewStyle().Foreground(lipgloss.Color("#F8F8F2"))
	statusOKStyle     = lipgloss.NewStyle().Background(lipgloss.Color("#00FF00")).Foreground(lipgloss.Color("#000000")).Bold(true).Padding(0, 1)
	statusFailedStyle = lipgloss.NewStyle().Background(lipgloss.Color("#FF3366")).Foreground(lipgloss.Color("#FFFFFF")).Bold(true).Padding(0, 1)
	infoLabelStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("#BD93F9")).Bold(true)

	dashStyle = lipgloss.NewStyle().
			Border(lipgloss.NormalBorder()).
			BorderForeground(lipgloss.Color("#6272A4")).
			Padding(0, 1)
	dashTitleStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("#FFB86C")).Bold(true)

	popupStyle = lipgloss.NewStyle().
			Border(lipgloss.DoubleBorder()).
			BorderForeground(lipgloss.Color("#FF5555")).
			Bold(true).
			Foreground(lipgloss.Color("#FF5555"))

	activeBtnStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("#282A36")).Background(lipgloss.Color("#F1FA8C")).Bold(true)
	inactiveBtnStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("#F8F8F2"))
)

type model struct {
	list         list.Model
	linksMap     map[FileKey][]FileInfo
	symlinksMap  map[string][]FileInfo
	currentDir   string
	selectedItem item
	historyStack []dirHistory
	state        appState
	quitBtnYes   bool
	termWidth    int
	termHeight   int
}

func (m model) Init() tea.Cmd {
	return nil
}

// scanFilesInDir returns format breakdown counts, total file count, hard link counts, and symlink counts
func scanFilesInDir(dirPath string) (map[string]int, int, int, int) {
	counts := make(map[string]int)
	total := 0
	hardlinksCount := 0
	symlinksCount := 0

	_ = filepath.WalkDir(dirPath, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}

		// Read Lstat safely to figure out link metadata metrics
		if info, err := os.Lstat(path); err == nil {
			if info.Mode()&os.ModeSymlink != 0 {
				symlinksCount++
			} else if sysStat, ok := info.Sys().(*syscall.Stat_t); ok {
				if sysStat.Nlink > 1 {
					hardlinksCount++
				}
			}
		}

		ext := strings.ToLower(filepath.Ext(path))
		ext = strings.TrimPrefix(ext, ".")

		if len(filterTypes) > 0 {
			for _, fType := range filterTypes {
				if ext == fType {
					counts[ext]++
					total++
					break
				}
			}
		} else {
			counts[ext]++
			total++
		}
		return nil
	})
	return counts, total, hardlinksCount, symlinksCount
}

func readDirectory(dirPath string, root1 string) []list.Item {
	var items []list.Item

	files, err := os.ReadDir(dirPath)
	if err != nil {
		return items
	}

	for _, f := range files {
		fullPath := filepath.Join(dirPath, f.Name())
		info, err := f.Info()
		if err != nil {
			continue
		}

		if f.IsDir() {
			typeCounts, totalFound, hlCount, slCount := scanFilesInDir(fullPath)
			if len(filterTypes) > 0 && totalFound == 0 {
				continue
			}

			var parts []string
			if len(filterTypes) > 0 {
				for _, fType := range filterTypes {
					if count, exists := typeCounts[fType]; exists && count > 0 {
						parts = append(parts, fmt.Sprintf("%d %s", count, fType))
					}
				}
			} else {
				parts = append(parts, fmt.Sprintf("%d files", totalFound))
			}

			// Interleave link breakdown details inside the panel labels list string metadata block
			var linkBreakdowns []string
			if hlCount > 0 {
				linkBreakdowns = append(linkBreakdowns, fmt.Sprintf("%d HL", hlCount))
			}
			if slCount > 0 {
				linkBreakdowns = append(linkBreakdowns, fmt.Sprintf("%d SL", slCount))
			}

			metricsLabel := strings.Join(parts, ", ")
			if len(linkBreakdowns) > 0 {
				metricsLabel += " | " + strings.Join(linkBreakdowns, ", ")
			}

			items = append(items, item{
				title:       f.Name() + "/ (" + metricsLabel + ")",
				description: "Directory",
				path:        fullPath,
				isDir:       true,
			})
		} else {
			if len(filterTypes) > 0 {
				ext := strings.ToLower(filepath.Ext(f.Name()))
				ext = strings.TrimPrefix(ext, ".")
				matched := false
				for _, fType := range filterTypes {
					if ext == fType {
						matched = true
						break
					}
				}
				if !matched {
					continue
				}
			}

			items = append(items, item{
				title:       f.Name(),
				description: fmt.Sprintf("%.2f MB", float64(info.Size())/(1024*1024)),
				path:        fullPath,
				isDir:       false,
			})
		}
	}
	return items
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		if m.state == stateConfirmQuit {
			switch msg.String() {
			case "esc", "q":
				m.state = stateExploring
				return m, nil
			case "left", "h", "shift+tab", "right", "l", "tab":
				m.quitBtnYes = !m.quitBtnYes
				return m, nil
			case "enter":
				if m.quitBtnYes {
					return m, tea.Quit
				}
				m.state = stateExploring
				return m, nil
			case "y", "Y":
				return m, tea.Quit
			case "n", "N":
				m.state = stateExploring
				return m, nil
			default:
				return m, nil
			}
		}

		if m.list.FilterState() == list.Filtering {
			break
		}

		switch msg.String() {
		case "ctrl+c", "q", "esc":
			m.state = stateConfirmQuit
			m.quitBtnYes = true
			return m, nil

		case "enter", "right", "l":
			if m.selectedItem.isDir {
				m.historyStack = append(m.historyStack, dirHistory{
					dirPath:     m.currentDir,
					cursorIndex: m.list.Index(),
				})

				m.currentDir = m.selectedItem.path
				dirItems := readDirectory(m.currentDir, srcPathA)
				m.list.SetItems(dirItems)
				m.list.Select(0)
				if len(dirItems) > 0 {
					m.selectedItem = dirItems[0].(item)
				}
				m.list.Title = fmt.Sprintf("Explorer: %s", m.currentDir)
				return m, nil
			}

		case "left", "backspace", "h":
			if len(m.historyStack) > 0 {
				lastIndex := len(m.historyStack) - 1
				previousState := m.historyStack[lastIndex]
				m.historyStack = m.historyStack[:lastIndex]

				m.currentDir = previousState.dirPath
				dirItems := readDirectory(m.currentDir, srcPathA)
				m.list.SetItems(dirItems)

				m.list.Select(previousState.cursorIndex)
				if activeItem := m.list.SelectedItem(); activeItem != nil {
					m.selectedItem = activeItem.(item)
				}

				m.list.Title = fmt.Sprintf("Explorer: %s", m.currentDir)
				return m, nil
			}
		}

	case tea.WindowSizeMsg:
		m.termWidth = msg.Width
		m.termHeight = msg.Height

		listWidth := msg.Width - 4
		listHeight := msg.Height - 17
		if listHeight < 5 {
			listHeight = 5
		}
		m.list.SetSize(listWidth, listHeight)
	}

	var cmd tea.Cmd
	m.list, cmd = m.list.Update(msg)

	if activeItem := m.list.SelectedItem(); activeItem != nil {
		m.selectedItem = activeItem.(item)
	}

	return m, cmd
}

func (m model) View() string {
	panelBorderWidth := m.termWidth - 4
	if panelBorderWidth < 10 {
		panelBorderWidth = 40
	}

	topPanelHeight := m.termHeight - 15
	if topPanelHeight < 5 {
		topPanelHeight = 5
	}

	if m.state == stateConfirmQuit {
		popupHeight := m.termHeight / 3
		if popupHeight < 7 {
			popupHeight = 7
		}
		popupWidth := (popupHeight * 4) / 3
		if popupWidth < 46 {
			popupWidth = 46
		}
		if popupWidth > m.termWidth-4 {
			popupWidth = m.termWidth - 4
		}

		var yesStr, noStr string
		if m.quitBtnYes {
			yesStr = activeBtnStyle.Render("[ YES ]")
			noStr = inactiveBtnStyle.Render("  NO  ")
		} else {
			yesStr = inactiveBtnStyle.Render("  YES  ")
			noStr = activeBtnStyle.Render("[ NO ]")
		}

		promptStr := "ARE YOU SURE YOU WANT TO QUIT?"

		promptBox := lipgloss.NewStyle().Width(popupWidth - 4).Align(lipgloss.Center).Render(promptStr)

		buttonsRow := lipgloss.JoinHorizontal(
			lipgloss.Center,
			yesStr,
			"         ",
			noStr,
		)
		centeredButtonsBox := lipgloss.NewStyle().Width(popupWidth - 4).Align(lipgloss.Center).Render(buttonsRow)

		popupBody := lipgloss.JoinVertical(
			lipgloss.Center,
			promptBox,
			"",
			centeredButtonsBox,
		)

		renderedBox := popupStyle.
			Width(popupWidth).
			Height(popupHeight).
			Align(lipgloss.Center, lipgloss.Center).
			Render(popupBody)

		return lipgloss.NewStyle().
			Width(m.termWidth).
			Height(m.termHeight).
			Align(lipgloss.Center, lipgloss.Center).
			Render(renderedBox)
	}

	filterDesc := "All Files"
	if len(filterTypes) > 0 {
		filterDesc = strings.Join(filterTypes, ", ")
	}

	var dashContent string
	if symlinkOnlyMode {
		dashContent = fmt.Sprintf(
			"%s %s\n%s %s\n%s %s | %s %s",
			dashTitleStyle.Render("Auditing Target (Explorer):"), fileStyle.Render(srcPathA),
			dashTitleStyle.Render("Operational Mode:"), statusOKStyle.Render("Standalone Symlink Evaluation"),
			dashTitleStyle.Render("Active Location:"), dirStyle.Render(m.currentDir),
			dashTitleStyle.Render("Extension Filters:"), fileStyle.Render(filterDesc),
		)
	} else {
		dashContent = fmt.Sprintf(
			"%s %s\n%s %s\n%s %s | %s %s",
			dashTitleStyle.Render("Target Directory A (Explorer):"), fileStyle.Render(srcPathA),
			dashTitleStyle.Render("Target Directory B (Cross-Ref):"), fileStyle.Render(srcPathB),
			dashTitleStyle.Render("Active Location:"), dirStyle.Render(m.currentDir),
			dashTitleStyle.Render("Extension Filters:"), fileStyle.Render(filterDesc),
		)
	}
	dashboardView := dashStyle.Width(panelBorderWidth).Render(dashContent)

	var bottomContent string
	if m.selectedItem.isDir {
		bottomContent = fmt.Sprintf("%s %s", infoLabelStyle.Render("Selected Folder:"), dirStyle.Render(m.selectedItem.path))
	} else {
		var linkStatus string
		var targets []string
		seenPaths := make(map[string]bool)

		stat, err := os.Lstat(m.selectedItem.path)
		isSymlinkFile := err == nil && (stat.Mode()&os.ModeSymlink != 0)

		if symlinkOnlyMode {
			if isSymlinkFile {
				resolvedSrc, err := filepath.EvalSymlinks(m.selectedItem.path)
				if err == nil {
					linkStatus = statusOKStyle.Render("✓ VALID SYMBOLIC POINTER")
					targets = append(targets, "Points to ➔ "+resolvedSrc)
				} else {
					linkStatus = statusFailedStyle.Render("✗ BROKEN SYMLINK")
					targets = append(targets, "Error resolving destination link")
				}
			} else {
				linkStatus = statusFailedStyle.Render("○ REGULAR CONVENTIONAL FILE")
				targets = append(targets, "This filesystem item does not contain a symbolic header pointer.")
			}
		} else {
			if err == nil {
				if sysStat, ok := stat.Sys().(*syscall.Stat_t); ok {
					key := FileKey{Dev: uint64(sysStat.Dev), Ino: sysStat.Ino}
					for _, l := range m.linksMap[key] {
						if strings.HasPrefix(l.Path, srcPathB) && !seenPaths[l.Path] {
							seenPaths[l.Path] = true
							targets = append(targets, l.Path+" (Hard Link)")
						}
					}
				}
			}

			resolvedSrc, err := filepath.EvalSymlinks(m.selectedItem.path)
			if err == nil {
				for _, l := range m.symlinksMap[resolvedSrc] {
					if strings.HasPrefix(l.Path, srcPathB) && !seenPaths[l.Path] {
						seenPaths[l.Path] = true
						targets = append(targets, l.Path+" (Symlink)")
					}
				}
			}

			if len(targets) > 0 {
				linkStatus = statusOKStyle.Render(fmt.Sprintf("✓ LINKED (%d structural matches found in Directory B)", len(targets)))
			} else {
				linkStatus = statusFailedStyle.Render("✗ NO DIRECT HARDLINK OR SYMLINK FOUND IN DESTINATION DIRECTORY B")
			}
		}

		bottomContent = fmt.Sprintf(
			"%s %s\n\n%s %s",
			infoLabelStyle.Render("Target File:"), fileStyle.Render(m.selectedItem.path),
			infoLabelStyle.Render("Link Status:"), linkStatus,
		)
		for _, t := range targets {
			if symlinkOnlyMode {
				bottomContent += fmt.Sprintf("\n  %s", fileStyle.Render(t))
			} else {
				bottomContent += fmt.Sprintf("\n  ➔ %s", fileStyle.Render(t))
			}
		}
	}

	explorerPanelStyle := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		Padding(1, 1).
		Width(panelBorderWidth).
		Height(topPanelHeight).
		BorderForeground(lipgloss.Color("#6272A4"))

	metaPanelStyle := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		Padding(1, 1).
		Width(panelBorderWidth).
		BorderForeground(lipgloss.Color("#FF79C6"))

	uiLayout := lipgloss.JoinVertical(
		lipgloss.Left,
		dashboardView,
		explorerPanelStyle.Render(m.list.View()),
		metaPanelStyle.Render(bottomContent),
	)

	return lipgloss.NewStyle().Margin(1, 2).Render(uiLayout)
}

type customItemDelegate struct {
	list.DefaultDelegate
}

func newCustomItemDelegate() customItemDelegate {
	d := list.NewDefaultDelegate()
	return customItemDelegate{DefaultDelegate: d}
}

func (d customItemDelegate) Render(w io.Writer, m list.Model, index int, listItem list.Item) {
	i, ok := listItem.(item)
	if !ok {
		return
	}

	isSelected := index == m.Index()

	var title string
	if i.isDir {
		title = dirStyle.Render(i.title)
	} else {
		title = fileStyle.Render(i.title)
	}

	if isSelected {
		title = lipgloss.NewStyle().Foreground(lipgloss.Color("#282A36")).Background(lipgloss.Color("#F1FA8C")).Bold(true).Render("▶ " + i.title)
	} else {
		title = "  " + title
	}

	fmt.Fprintf(w, "%s\n%s", title, lipgloss.NewStyle().Foreground(lipgloss.Color("#6272A4")).Render("    "+i.description))
}

func main() {
	fsCmd := flag.NewFlagSet("linkscout", flag.ExitOnError)

	symlinkOpt := fsCmd.Bool("s", false, "Enable standalone single-folder Symlink evaluation mode")
	fsCmd.BoolVar(symlinkOpt, "symlinks", false, "Enable standalone single-folder Symlink evaluation mode")

	formatOpt := fsCmd.String("f", "", "Filter inventory matching target extension variants (comma-separated)")
	fsCmd.StringVar(formatOpt, "formats", "", "Filter inventory matching target extension variants (comma-separated)")

	fsCmd.Usage = func() {
		fmt.Println("LinkScout - Advanced System File Link & Storage Topology Auditor")
		fmt.Println("\nUsage Modes:")
		fmt.Println("  1. Cross-Reference Audit (Two paths required):")
		fmt.Println("     linkscout <directory_a> <directory_b> [-f=ext,ext]")
		fmt.Println("  2. Standalone Symlink Check (One path required + '-s' or '--symlinks'):")
		fmt.Println("     linkscout <directory_a> --symlinks [-f=ext,ext]")
		fmt.Println("\nFlags Configuration Options (Can be passed anywhere):")
		fsCmd.PrintDefaults()
		os.Exit(1)
	}

	var flagsArgs []string
	var positionalArgs []string

	for i := 1; i < len(os.Args); i++ {
		arg := os.Args[i]
		if strings.HasPrefix(arg, "-") {
			flagsArgs = append(flagsArgs, arg)
			if !strings.Contains(arg, "=") && i+1 < len(os.Args) && !strings.HasPrefix(os.Args[i+1], "-") {
				flagsArgs = append(flagsArgs, os.Args[i+1])
				i++
			}
		} else {
			positionalArgs = append(positionalArgs, arg)
		}
	}

	_ = fsCmd.Parse(flagsArgs)

	symlinkOnlyMode = *symlinkOpt

	if symlinkOnlyMode {
		if len(positionalArgs) < 1 {
			fmt.Println("Error: Symlink auditing mode requires at least one tracking target path specification.")
			fsCmd.Usage()
		}
		srcPathA, _ = filepath.Abs(positionalArgs[0])
	} else {
		if len(positionalArgs) < 2 {
			fmt.Println("Error: Structural Cross-reference analysis mode requires both directory A and directory B target definitions.")
			fsCmd.Usage()
		}
		srcPathA, _ = filepath.Abs(positionalArgs[0])
		srcPathB, _ = filepath.Abs(positionalArgs[1])
	}

	if *formatOpt != "" {
		rawInput := strings.ToLower(*formatOpt)
		rawSplits := strings.Split(rawInput, ",")
		for _, s := range rawSplits {
			trimmed := strings.TrimSpace(s)
			trimmed = strings.TrimPrefix(trimmed, ".")
			if trimmed != "" {
				filterTypes = append(filterTypes, trimmed)
			}
		}
	}

	fmt.Printf("Analyzing tree architectures. Cataloging hardware Inodes and structural Symlinks...\n")

	linksMap := make(map[FileKey][]FileInfo)
	symlinksMap := make(map[string][]FileInfo)

	scanDir := func(root string) {
		if root == "" { return }
		_ = filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
			if err != nil || info.IsDir() {
				return nil
			}

			if info.Mode()&os.ModeSymlink != 0 {
				resolvedPath, err := filepath.EvalSymlinks(path)
				if err == nil {
					symlinksMap[resolvedPath] = append(symlinksMap[resolvedPath], FileInfo{Path: path, Size: info.Size()})
				}
				return nil
			}

			if sysStat, ok := info.Sys().(*syscall.Stat_t); ok {
				key := FileKey{Dev: uint64(sysStat.Dev), Ino: sysStat.Ino}
				linksMap[key] = append(linksMap[key], FileInfo{Path: path, Size: info.Size()})

				absPath, err := filepath.Abs(path)
				if err == nil {
					symlinksMap[absPath] = append(symlinksMap[absPath], FileInfo{Path: path, Size: info.Size()})
				}
			}
			return nil
		})
	}

	scanDir(srcPathA)
	if !symlinkOnlyMode {
		scanDir(srcPathB)
	}

	initialItems := readDirectory(srcPathA, srcPathA)

	l := list.New(initialItems, newCustomItemDelegate(), 0, 0)
	l.Title = "FILE SYSTEM CATALOG INDEX"
	l.Styles.Title = titleStyle
	l.KeyMap.ForceQuit.SetEnabled(false)

	m := model{
		list:        l,
		linksMap:    linksMap,
		symlinksMap: symlinksMap,
		currentDir:  srcPathA,
		state:       stateExploring,
		quitBtnYes:  true,
	}

	if len(initialItems) > 0 {
		m.selectedItem = initialItems[0].(item)
	}

	p := tea.NewProgram(m, tea.WithAltScreen())
	if _, err := p.Run(); err != nil {
		fmt.Printf("Fatal runtime disruption: %v", err)
		os.Exit(1)
	}
}
