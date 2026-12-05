package service

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestPlanAndStreamDummyPDF_ExactSizes(t *testing.T) {
	minPlan, err := PlanDummyPDF(DummyPDFOptions{Pages: 1, PageSize: "a4", Orientation: "portrait"})
	if err != nil {
		t.Fatalf("PlanDummyPDF min failed: %v", err)
	}

	targets := []int64{
		minPlan.MinBytes,
		minPlan.MinBytes + 1,
		minPlan.MinBytes + 17,
		minPlan.MinBytes + 71,
		minPlan.MinBytes + 127,
		minPlan.MinBytes + 128,
		1000,
		1024,
		9999,
		10000,
		10001,
		100 * 1024,
		1024 * 1024,
	}

	for _, target := range targets {
		plan, err := PlanDummyPDF(DummyPDFOptions{
			Pages:       2,
			PageSize:    "letter",
			Orientation: "mixed",
			TargetBytes: target,
			Label:       "QA (Test) \\ #1",
			Title:       "Test Title",
			Author:      "Susanta — Dev",
		})
		if err != nil {
			t.Fatalf("target=%d PlanDummyPDF failed: %v", target, err)
		}
		if target >= plan.MinBytes && plan.TotalBytes != target {
			t.Fatalf("target=%d got TotalBytes=%d", target, plan.TotalBytes)
		}

		var buf bytes.Buffer
		if err := StreamDummyPDF(context.Background(), &buf, plan, nil); err != nil {
			t.Fatalf("target=%d StreamDummyPDF failed: %v", target, err)
		}
		if int64(buf.Len()) != plan.TotalBytes {
			t.Fatalf("target=%d streamed %d bytes, planned %d", target, buf.Len(), plan.TotalBytes)
		}
		if !bytes.HasPrefix(buf.Bytes(), []byte("%PDF-1.4\n")) {
			t.Fatalf("target=%d missing PDF-1.4 header", target)
		}
		if !strings.HasSuffix(buf.String(), "%%EOF\n") {
			t.Fatalf("target=%d missing %%EOF", target)
		}
	}
}

func TestPlanDummyPDF_ClampsBelowMinimum(t *testing.T) {
	plan, err := PlanDummyPDF(DummyPDFOptions{
		Pages:       5,
		PageSize:    "a4",
		TargetBytes: 100,
	})
	if err != nil {
		t.Fatalf("PlanDummyPDF failed: %v", err)
	}
	if !plan.Clamped {
		t.Fatalf("expected Clamped=true when TargetBytes < MinBytes")
	}
	if plan.TotalBytes != plan.MinBytes {
		t.Fatalf("expected TotalBytes=%d, got %d", plan.MinBytes, plan.TotalBytes)
	}
}

func TestStreamDummyPDF_ValidatesWithQPDF(t *testing.T) {
	if _, err := exec.LookPath("qpdf"); err != nil {
		t.Skip("qpdf not installed")
	}

	tmpDir := t.TempDir()
	for _, tc := range []struct {
		name string
		opts DummyPDFOptions
	}{
		{
			name: "min_1page.pdf",
			opts: DummyPDFOptions{Pages: 1, PageSize: "a4", Orientation: "portrait"},
		},
		{
			name: "header_pad_3pages.pdf",
			opts: DummyPDFOptions{Pages: 3, PageSize: "legal", Orientation: "landscape", TargetBytes: 1550},
		},
		{
			name: "stream_pad_mixed_meta.pdf",
			opts: DummyPDFOptions{
				Pages:       4,
				PageSize:    "a3",
				Orientation: "mixed",
				TargetBytes: 256 * 1024,
				Label:       "Upload Test",
				Title:       "Dummy Report",
				Author:      "Toolbox QA",
				Subject:     "Boundary",
				Creator:     "The Toolbox",
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plan, err := PlanDummyPDF(tc.opts)
			if err != nil {
				t.Fatalf("PlanDummyPDF failed: %v", err)
			}
			var buf bytes.Buffer
			if err := StreamDummyPDF(context.Background(), &buf, plan, nil); err != nil {
				t.Fatalf("StreamDummyPDF failed: %v", err)
			}
			if tc.opts.TargetBytes > 0 && int64(buf.Len()) != tc.opts.TargetBytes {
				t.Fatalf("expected %d bytes, got %d", tc.opts.TargetBytes, buf.Len())
			}

			outPath := filepath.Join(tmpDir, tc.name)
			if err := os.WriteFile(outPath, buf.Bytes(), 0600); err != nil {
				t.Fatalf("write temp pdf: %v", err)
			}

			cmd := exec.Command("qpdf", "--check", outPath)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("qpdf --check failed: %v\n%s", err, string(out))
			}
		})
	}
}

func TestStreamDummyPDF_Large2GBPlanDoesNotAllocatePadding(t *testing.T) {
	plan, err := PlanDummyPDF(DummyPDFOptions{
		Pages:       2000,
		PageSize:    "a4",
		Orientation: "mixed",
		TargetBytes: MaxDummyPDFBytes,
	})
	if err != nil {
		t.Fatalf("PlanDummyPDF 2 GiB failed: %v", err)
	}
	if plan.TotalBytes != MaxDummyPDFBytes {
		t.Fatalf("expected %d, got %d", MaxDummyPDFBytes, plan.TotalBytes)
	}
}
