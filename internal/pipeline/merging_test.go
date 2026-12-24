// Licensed to The Moov Authors under one or more contributor
// license agreements. See the NOTICE file distributed with
// this work for additional information regarding copyright
// ownership. The Moov Authors licenses this file to you under
// the Apache License, Version 2.0 (the "License"); you may
// not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing,
// software distributed under the License is distributed on an
// "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
// KIND, either express or implied.  See the License for the
// specific language governing permissions and limitations
// under the License.

package pipeline

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/moov-io/ach"
	"github.com/moov-io/achgateway/internal/incoming"
	"github.com/moov-io/achgateway/internal/service"
	"github.com/moov-io/achgateway/internal/storage"
	"github.com/moov-io/achgateway/internal/upload"
	"github.com/moov-io/achgateway/pkg/models"
	"github.com/moov-io/base"
	"github.com/moov-io/base/log"

	"github.com/stretchr/testify/require"
)

func TestMerging__getCanceledFiles(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "test-2024")
	require.NoError(t, os.MkdirAll(dir, 0777))

	name1 := base.ID() + ".ach"
	xfer1 := write(t, filepath.Join(dir, name1), nil)
	write(t, filepath.Join(dir, xfer1+".canceled"), nil)

	name2 := base.ID() + ".ach"
	write(t, filepath.Join(dir, name2), nil)

	name3 := base.ID() + ".ach"
	write(t, filepath.Join(dir, name3+".canceled"), nil)

	fs, err := storage.NewFilesystem(root)
	require.NoError(t, err)

	m := &filesystemMerging{
		storage: fs,
	}

	matches, err := m.getCanceledFiles(context.Background(), "test-2024")
	require.NoError(t, err)

	require.Len(t, matches, 2)
	require.ElementsMatch(t, []string{name1, name3}, matches)
}

func TestMerging__getNonCanceledMatches(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "test-2021")
	require.NoError(t, os.Mkdir(dir, 0777))

	xfer1 := write(t, filepath.Join(dir, base.ID()+".ach"), nil)

	cancel1 := write(t, filepath.Join(dir, base.ID()+".ach.canceled"), nil)

	xfer2 := write(t, filepath.Join(dir, base.ID()+".ach"), nil)
	cancel2 := write(t, filepath.Join(dir, xfer2+".canceled"), nil)

	fs, err := storage.NewFilesystem(root)
	require.NoError(t, err)

	m := &filesystemMerging{
		storage: fs,
	}

	matches, err := m.getNonCanceledMatches(context.Background(), "test-2021")
	require.NoError(t, err)

	require.Len(t, matches, 1)
	require.Contains(t, matches[0], filepath.Join("test-2021", xfer1))

	require.NotContains(t, matches[0], filepath.Join("test-2021", cancel1))
	require.NotContains(t, matches[0], filepath.Join("test-2021", xfer2))
	require.NotContains(t, matches[0], filepath.Join("test-2021", cancel2))
}

func read(t testing.TB, where string) *ach.File {
	t.Helper()

	file, err := ach.ReadFile(where)
	if err != nil {
		t.Fatal(err)
	}
	return file
}

func write(t *testing.T, where string, contents []byte) string {
	t.Helper()
	err := os.WriteFile(where, contents, 0600)
	if err != nil {
		t.Fatal(err)
	}
	_, filename := filepath.Split(where)
	return filename
}

func TestMerging_fileAcceptor(t *testing.T) {
	name1 := base.ID() + ".ach"
	name2 := base.ID() + ".ach"
	json1 := base.ID() + ".json"

	output := fileAcceptor(nil)(name1)
	require.Equal(t, ach.AcceptFile, output)

	output = fileAcceptor([]string{name1})(name1)
	require.Equal(t, ach.SkipFile, output)

	output = fileAcceptor([]string{name1})(name2)
	require.Equal(t, ach.AcceptFile, output)

	output = fileAcceptor(nil)(json1)
	require.Equal(t, ach.SkipFile, output)

	output = fileAcceptor([]string{name1})(json1)
	require.Equal(t, ach.SkipFile, output)
}

func TestMerging_mappings(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip()
	}

	dir := t.TempDir()

	logger := log.NewTestLogger()
	shard := service.Shard{
		Name:        "SD-testing",
		UploadAgent: "mock",
	}
	cfg := service.UploadAgents{
		Agents: []service.UploadAgent{
			{
				ID:   "mock",
				Mock: &service.MockAgent{},
			},
		},
		Merging: service.Merging{
			Storage: storage.Config{
				Filesystem: storage.FilesystemConfig{
					Directory: dir,
				},
				Encryption: storage.EncryptionConfig{
					AES: &storage.AESConfig{
						Base64Key: base64.RawStdEncoding.EncodeToString([]byte("1111111111111111")),
					},
					Encoding: "base64",
				},
			},
		},
	}

	merging, err := NewMerging(logger, shard, cfg)
	require.NoError(t, err)

	enqueueFile(t, merging, filepath.Join("testdata", "ppd-debit.ach"))
	enqueueFile(t, merging, filepath.Join("testdata", "ppd-debit2.ach"))
	enqueueFile(t, merging, filepath.Join("testdata", "ppd-debit3.ach"))
	enqueueFile(t, merging, filepath.Join("testdata", "ppd-debit4.ach"))
	enqueueFile(t, merging, filepath.Join("testdata", "duplicate-trace.ach"))

	// Sanity check the directory
	m, ok := merging.(*filesystemMerging)
	require.True(t, ok)

	// Write an invalid ACH file that we cancel (serves both to check that we don't open it and that it's not merged)
	foo2Path := filepath.Join("mergable", "SD-testing", "foo2.ach")
	err = m.storage.WriteFile(foo2Path, nil)
	require.NoError(t, err)

	// Verify file is written
	require.Eventually(t, func() bool {
		fd, err := m.storage.Open(foo2Path)
		if fd != nil {
			defer fd.Close()
		}
		return err == nil
	}, 10*time.Second, 500*time.Millisecond)

	cancelResponse, err := merging.HandleCancel(context.Background(), incoming.CancelACHFile{
		FileID:   "foo2.ach",
		ShardKey: "SD-testing",
	})
	require.NoError(t, err)
	require.True(t, cancelResponse.Successful)

	canceledFiles := []string{"foo2.ach"}
	mappings, mapErrs := m.buildDirMapping(filepath.Join("mergable", "SD-testing"), canceledFiles)
	require.Empty(t, mapErrs)

	for key, filenames := range mappings {
		require.NotEmpty(t, filenames)
		for _, filename := range filenames {
			switch filename {
			case "ppd-debit.ach", "duplicate-trace.ach":
				require.Contains(t, key, "076401255655291")
			case "ppd-debit2.ach":
				require.Contains(t, key, "076401255655292")
			case "ppd-debit3.ach":
				require.Contains(t, key, "076401255655293")
			case "ppd-debit4.ach":
				require.Contains(t, key, "076401255655294")
			}
		}
	}

	ctx := context.Background()
	merged, err := m.WithEachMerged(ctx, func(_ context.Context, idx int, _ upload.Agent, _ *ach.File) (string, error) {
		return fmt.Sprintf("MAPPING-%d.ach", idx), nil
	})
	require.NoError(t, err)
	require.Len(t, merged, 1)

	validateOpts := merged[0].ACHFile.GetValidation()
	require.NotNil(t, validateOpts)
	require.True(t, validateOpts.RequireABAOrigin)
	require.False(t, validateOpts.AllowZeroBatches)

	mapped, leftover := m.findInputFilepaths(mappings, merged)
	require.Len(t, mapped, 1)
	require.Zero(t, leftover)

	expected := []string{"duplicate-trace.ach", "ppd-debit.ach", "ppd-debit2.ach", "ppd-debit3.ach", "ppd-debit4.ach"}
	require.ElementsMatch(t, expected, mapped[0].InputFilepaths)
	require.Equal(t, "MAPPING-0.ach", mapped[0].UploadedFilename)
	require.Empty(t, missingMappedInputFiles(expected, mapped))
	require.Len(t, mapped[0].ACHFile.Batches, 2)
}

func enqueueFile(tb testing.TB, merging XferMerging, path string) {
	tb.Helper()

	file, err := ach.ReadFile(path)
	if err != nil {
		tb.Fatalf("reading %s failed: %v", path, err)
	}

	// Add ValidateOpts to a special file
	dir, filename := filepath.Split(path)
	switch filename {
	case "ppd-debit.ach":
		fd, err := os.Open(filepath.Join(dir, "ppd-debit.json"))
		require.NoError(tb, err)
		defer fd.Close()

		var opts ach.ValidateOpts
		err = json.NewDecoder(fd).Decode(&opts)
		require.NoError(tb, err)

		file.SetValidation(&opts)

	case "duplicate-trace.ach":
		require.NoError(tb, file.Create()) // fix EntryHash
	}

	err = merging.HandleXfer(context.Background(), incoming.ACHFile{
		FileID:   filename,
		ShardKey: "SD-testing",
		File:     file,
	})
	if err != nil {
		tb.Fatalf("handling xfer %s failed: %v", path, err)
	}
}

func TestMerging__writeACHFile(t *testing.T) {
	dir := t.TempDir()
	fsys, err := storage.NewFilesystem(dir)
	require.NoError(t, err)

	m := &filesystemMerging{
		logger: log.NewTestLogger(),
		shard: service.Shard{
			Name: "testing",
		},
		storage: fsys,
	}

	file := read(t, filepath.Join("..", "..", "testdata", "ppd-debit.ach"))
	file.Header.ImmediateOrigin = "ABCDEFGHIJ"
	file.Header.ImmediateDestination = "123456780"

	fileID := base.ID()
	xfer := models.QueueACHFile{
		FileID:   fileID,
		ShardKey: "testing",
		File:     file,
	}
	xfer.SetValidation(&ach.ValidateOpts{
		BypassOriginValidation:      true,
		BypassDestinationValidation: true,
	})

	err = m.HandleXfer(context.Background(), incoming.ACHFile(xfer))
	require.NoError(t, err)

	// Verify the .ach and .json files were written
	mergableFilenames := getFilenames(t, m.storage, "mergable/testing")
	expected := []string{fileID + ".ach", fileID + ".json"}
	require.ElementsMatch(t, expected, mergableFilenames)

	var mergeConditions ach.Conditions
	opts := m.createMergeDirOptions(nil)
	opts.SubDirectories = true

	merged, err := ach.MergeDir("mergable", mergeConditions, opts)
	require.NoError(t, err)
	require.Len(t, merged, 1)

	validateOpts := merged[0].GetValidation()
	require.False(t, validateOpts.SkipAll)
	require.True(t, validateOpts.BypassOriginValidation)
	require.True(t, validateOpts.BypassDestinationValidation)

	var buf bytes.Buffer
	err = ach.NewWriter(&buf).Write(merged[0])
	require.NoError(t, err)

	// Verify the file pending contents
	require.True(t, bytes.HasPrefix(buf.Bytes(), []byte("101 123456780ABCDEFGHIJ")))
	require.Equal(t, "ABCDEFGHIJ", file.Header.ImmediateOrigin)
	require.Equal(t, "123456780", file.Header.ImmediateDestination)

	buf.Reset() // zero out
	err = ach.NewWriter(&buf).Write(merged[0])
	require.NoError(t, err)

	require.True(t, bytes.HasPrefix(buf.Bytes(), []byte("101 123456780ABCDEFGHIJ")))
	require.Equal(t, "ABCDEFGHIJ", merged[0].Header.ImmediateOrigin)
	require.Equal(t, "123456780", merged[0].Header.ImmediateDestination)
}

func getFilenames(t *testing.T, fsys fs.FS, dir string) []string {
	t.Helper()

	f, ok := fsys.(fs.ReadDirFS)
	if !ok {
		t.Fatalf("unexpected %T wanted fs.ReadDirFS", fsys)
	}

	items, err := f.ReadDir(dir)
	require.NoError(t, err)

	out := make([]string, len(items))
	for i := range items {
		out[i] = items[i].Name()
	}
	return out
}

func TestMerging__saveMergedFile(t *testing.T) {
	dir := t.TempDir()
	fsys, err := storage.NewFilesystem(dir)
	require.NoError(t, err)

	m := &filesystemMerging{
		logger: log.NewTestLogger(),
		shard: service.Shard{
			Name: "testing",
		},
		storage: fsys,
	}

	file := read(t, filepath.Join("..", "..", "testdata", "ppd-debit.ach"))
	file.SetValidation(&ach.ValidateOpts{
		RequireABAOrigin: true,
	})

	require.NoError(t, m.storage.MkdirAll("uploaded"))
	err = m.saveMergedFile(context.Background(), "uploaded", file)
	require.NoError(t, err)

	mergableFilenames := getFilenames(t, m.storage, "uploaded")
	expected := []string{
		"bb844ebc5b7f53a447a8bcff0c5a116b92b978657fddcf0d4f54b7ed991fa8b7.ach", // sha256 hash
		"bb844ebc5b7f53a447a8bcff0c5a116b92b978657fddcf0d4f54b7ed991fa8b7.json",
	}
	require.ElementsMatch(t, expected, mergableFilenames)
}

func TestMerging_ValidateFileIDPaths(t *testing.T) {
	tests := []struct {
		name     string
		fileID   string
		wantPath string
		wantErr  string
	}{
		{name: "plain", fileID: "2026-12-24-payroll-1", wantPath: "2026-12-24-payroll-1.ach"},
		{name: "with .ach suffix", fileID: "payroll-1.ach", wantPath: "payroll-1.ach"},
		{name: "uuid", fileID: "3f0c2a52-8d0e-4a51-9a57-0b4f3f7f7a11", wantPath: "3f0c2a52-8d0e-4a51-9a57-0b4f3f7f7a11.ach"},
		{name: "single dot", fileID: "payroll.v2", wantPath: "payroll.v2.ach"},
		{name: "spaces", fileID: "payroll 1", wantPath: "payroll 1.ach"},
		{name: "empty", fileID: "", wantErr: "must not be empty"},
		{name: "only .ach", fileID: ".ach", wantErr: "must not be empty"},
		{name: "dot", fileID: ".", wantErr: "must not be empty"},
		{name: "slash", fileID: "2026/12/24/payroll-1", wantErr: "must not contain a path separator"},
		{name: "trailing slash", fileID: "payroll-1/", wantErr: "must not contain a path separator"},
		{name: "parent with slash", fileID: "../payroll-1", wantErr: "must not contain a path separator"},
		{name: "backslash", fileID: `..\payroll-1`, wantErr: "must not contain a path separator"},
		{name: "windows subdirectories", fileID: `2026\12\payroll-1`, wantErr: "must not contain a path separator"},
		{name: "windows drive", fileID: `C:\payroll-1`, wantErr: "must not contain a path separator"},
		{name: "colon", fileID: "acme:payroll-1", wantPath: "acme:payroll-1.ach"},

		{name: "trailing dot", fileID: "payroll.", wantErr: "must not contain a parent directory element"},
		{name: "parent before .ach", fileID: "payroll..ach", wantErr: "must not contain a parent directory element"},
		{name: "absolute", fileID: "/payroll-1", wantErr: "must not contain a path separator"},
		{name: "parent element", fileID: "payroll..1", wantErr: "must not contain a parent directory element"},
		{name: "NUL byte", fileID: "payroll\x00-1", wantErr: "must not contain a NUL byte"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if tc.name == "colon" && runtime.GOOS == "windows" {
				path, err := mergablePath("SD-test", tc.fileID)
				require.ErrorContains(t, err, "must not contain a volume separator")
				require.Empty(t, path)
				return
			}
			path, err := mergablePath("SD-test", tc.fileID)
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				require.ErrorContains(t, err, "invalid fileID")
				require.Empty(t, path)
				return
			}
			require.NoError(t, err)
			require.Equal(t, filepath.Join("mergable", "SD-test", tc.wantPath), path)
		})
	}
}

func TestMerging_FileIDPathValidation(t *testing.T) {
	file, err := ach.ReadFile(filepath.Join("..", "..", "testdata", "ppd-debit.ach"))
	require.NoError(t, err)

	invalid := []string{"", "../payroll-1", `..\payroll-1`, "sub/payroll-1", `sub\payroll-1`, "/payroll-1", "payroll\x00-1"}

	for _, fileID := range invalid {
		t.Run(fmt.Sprintf("queue %q", fileID), func(t *testing.T) {
			merging, dir := testMergingSetup(t, service.Shard{Name: "SD-file-id"})

			err := merging.HandleXfer(context.Background(), incoming.ACHFile{
				FileID:   fileID,
				ShardKey: "SD-file-id",
				File:     file,
			})
			require.ErrorContains(t, err, "invalid fileID")

			entries, err := os.ReadDir(filepath.Join(dir, "mergable"))
			if err == nil {
				for _, e := range entries {
					require.Equal(t, "SD-file-id", e.Name())
					files, err := os.ReadDir(filepath.Join(dir, "mergable", e.Name()))
					require.NoError(t, err)
					require.Empty(t, files)
				}
			}
		})

		t.Run(fmt.Sprintf("cancel %q", fileID), func(t *testing.T) {
			merging, dir := testMergingSetup(t, service.Shard{Name: "SD-file-id"})
			enqueuePPD(t, merging, "SD-file-id", "payroll-1", 100, true, 1)

			resp, err := merging.HandleCancel(context.Background(), incoming.CancelACHFile{
				FileID:   fileID,
				ShardKey: "SD-file-id",
			})
			require.ErrorContains(t, err, "invalid fileID")
			require.False(t, resp.Successful)
			require.Equal(t, fileID, resp.FileID)

			require.FileExists(t, filepath.Join(dir, "mergable", "SD-file-id", "payroll-1.ach"))
			require.NoFileExists(t, filepath.Join(dir, "mergable", "SD-file-id", "payroll-1.ach.canceled"))
		})
	}

	// Valid fileIDs keep working for queue and cancel.
	for _, fileID := range []string{"payroll-1", "payroll-1.ach", "payroll.v2"} {
		t.Run(fmt.Sprintf("valid %q", fileID), func(t *testing.T) {
			merging, dir := testMergingSetup(t, service.Shard{Name: "SD-file-id"})

			err := merging.HandleXfer(context.Background(), incoming.ACHFile{
				FileID:   fileID,
				ShardKey: "SD-file-id",
				File:     file,
			})
			require.NoError(t, err)

			name := strings.TrimSuffix(fileID, ".ach") + ".ach"
			require.FileExists(t, filepath.Join(dir, "mergable", "SD-file-id", name))

			resp, err := merging.HandleCancel(context.Background(), incoming.CancelACHFile{
				FileID:   fileID,
				ShardKey: "SD-file-id",
			})
			require.NoError(t, err)
			require.True(t, resp.Successful)
			require.FileExists(t, filepath.Join(dir, "mergable", "SD-file-id", name+".canceled"))
		})
	}
}

func TestMerging_ValidateFileIDPaths_WindowsVolume(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("volume separators are only special on Windows")
	}
	for _, fileID := range []string{"C:payroll-1", "acme:payroll-1"} {
		path, err := mergablePath("SD-test", fileID)
		require.ErrorContains(t, err, "must not contain a volume separator", fileID)
		require.Empty(t, path)
	}
}

func TestMergableFilePath_PendingFileNames(t *testing.T) {
	path, err := mergableFilePath("SD-test", "payroll-1.ach", "payroll-1.ach")
	require.NoError(t, err)
	require.Equal(t, filepath.Join("mergable", "SD-test", "payroll-1.ach"), path)

	path, err = mergableFilePath("SD-test", "payroll-1.json", "payroll-1.json")
	require.NoError(t, err)
	require.Equal(t, filepath.Join("mergable", "SD-test", "payroll-1.json"), path)

	for _, name := range []string{"", "..", "../SD-other/payroll-1.ach", `..\SD-other\payroll-1.ach`, "sub/payroll-1.ach"} {
		path, err := mergableFilePath("SD-test", name, name)
		require.Error(t, err, name)
		require.Empty(t, path)
	}
}
