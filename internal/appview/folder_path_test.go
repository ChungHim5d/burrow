package appview

import (
	"context"
	"errors"
	"strings"
	"testing"

	"Burrow/internal/mole"
)

func TestValidateScanFolderRejectsUnsafePaths(t *testing.T) {
	drives := []DriveInfo{
		{Letter: "C", Type: DriveWindows},
		{Letter: "D", Type: DriveFixed},
		{Letter: "Z", Type: DriveNetwork},
	}
	bad := []struct {
		path string
		want error
	}{
		{`\\server\share\folder`, ErrFolderNetwork},
		{`\\server\share`, ErrFolderNetwork},
		{`//server/share/folder`, ErrFolderNetwork},
		{`\\?\C:\Folder`, ErrFolderNetwork},
		{`\\?\UNC\server\share\folder`, ErrFolderNetwork},
		{`\\.\C:\Folder`, ErrFolderNetwork},
		{`Z:\Shared\Folder`, ErrFolderNetwork},
		{`z:\Shared`, ErrFolderNetwork},
		{`C:\Folder.`, ErrFolderPathShape},
		{`C:\Folder `, ErrFolderPathShape},
		{`C:\Folder.\Sub`, ErrFolderPathShape},
		{`C:\Folder \Sub`, ErrFolderPathShape},
		{`C:\Folder:stream`, ErrFolderPathShape},
		{`C:\Folder\name.txt:ads`, ErrFolderPathShape},
		{`Folder`, ErrFolderPathShape},
		{`C:Folder`, ErrFolderPathShape},
		{`\Folder`, ErrFolderPathShape},
		{`1:\Folder`, ErrFolderPathShape},
		{`C:\Foo\..\Bar`, ErrFolderPathShape},
		{``, ErrFolderNotFound},
		{`   `, ErrFolderNotFound},
	}
	for _, c := range bad {
		got, err := ValidateScanFolder(c.path, drives)
		if err == nil {
			t.Errorf("ValidateScanFolder(%q) = %q, want refusal", c.path, got)
			continue
		}
		if !errors.Is(err, c.want) {
			t.Errorf("ValidateScanFolder(%q) err = %v, want %v", c.path, err, c.want)
		}
		// Refusals are plain words for people, never raw path syntax.
		if strings.Contains(err.Error(), "\\\\") || strings.Contains(err.Error(), "\\") {
			t.Errorf("ValidateScanFolder(%q) error is not plain words: %q", c.path, err.Error())
		}
	}
	good := map[string]string{
		`C:\Folder`:            `C:\Folder`,
		`C:\Folder\`:           `C:\Folder`,
		`D:\Data\Sub Folder`:   `D:\Data\Sub Folder`,
		`c:\lower\path`:        `c:\lower\path`,
		`C:/Mixed/Slashes`:     `C:\Mixed\Slashes`,
		`C:\Program Files\App`: `C:\Program Files\App`,
	}
	for in, want := range good {
		got, err := ValidateScanFolder(in, drives)
		if err != nil {
			t.Errorf("ValidateScanFolder(%q) = %v, want %q", in, err, want)
			continue
		}
		if got != want {
			t.Errorf("ValidateScanFolder(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestDiskHubChooseFolderRefusesNetworkAndLetsLocalThrough(t *testing.T) {
	drives := []DriveInfo{
		{Letter: "C", Label: "Windows", Type: DriveWindows},
		{Letter: "Z", Label: "Share", Type: DriveNetwork},
	}
	h := NewDiskHub(func(ctx context.Context, path string) (mole.AnalyzeResult, error) {
		return mole.AnalyzeResult{ScanStatus: mole.Opt[string]{Value: mole.ScanComplete, OK: true}}, nil
	}, func() ([]DriveInfo, error) { return drives, nil }, "C", "")
	// Network-shaped paths are refused before any existence check, with a
	// plain message, and leave the current target alone.
	before := h.Payload().Target
	for _, bad := range []string{`\\server\share`, `\\?\C:\Windows`, `\\.\C:\Windows`, `Z:\Data`} {
		p, err := h.ChooseFolder(bad)
		if err == nil {
			t.Fatalf("ChooseFolder(%q) accepted", bad)
		}
		if p.Target.ID != before.ID {
			t.Fatalf("ChooseFolder(%q) changed target", bad)
		}
		if !errors.Is(err, ErrFolderNetwork) {
			t.Fatalf("ChooseFolder(%q) err = %v, want network refusal", bad, err)
		}
	}
}
