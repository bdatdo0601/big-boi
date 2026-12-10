package store

import (
	"context"
	"fmt"
	"time"

	"github.com/bdatdo0601/big-boi/internal/model"
)

// LegacyGalleryPhotos lists the 35 original gallery images hosted under /assets/legacy/PHOTO_UPLOAD/.
var LegacyGalleryPhotos = []model.GalleryPhoto{
	{Key: "paintball.jpeg", URL: "/assets/legacy/PHOTO_UPLOAD/paintball.jpeg"},
	{Key: "imf_int (1).jpg", URL: "/assets/legacy/PHOTO_UPLOAD/imf_int%20(1).jpg"},
	{Key: "fded2b07-77a8-44bc-9c1b-0fc066e4fc42-1_all_10967.jpg", URL: "/assets/legacy/PHOTO_UPLOAD/fded2b07-77a8-44bc-9c1b-0fc066e4fc42-1_all_10967.jpg"},
	{Key: "fded2b07-77a8-44bc-9c1b-0fc066e4fc42-1_all_10849.jpg", URL: "/assets/legacy/PHOTO_UPLOAD/fded2b07-77a8-44bc-9c1b-0fc066e4fc42-1_all_10849.jpg"},
	{Key: "fded2b07-77a8-44bc-9c1b-0fc066e4fc42-1_all_10789.jpg", URL: "/assets/legacy/PHOTO_UPLOAD/fded2b07-77a8-44bc-9c1b-0fc066e4fc42-1_all_10789.jpg"},
	{Key: "PXL_20231115_032804656.jpg", URL: "/assets/legacy/PHOTO_UPLOAD/PXL_20231115_032804656.jpg"},
	{Key: "PXL_20220825_234416489.jpg", URL: "/assets/legacy/PHOTO_UPLOAD/PXL_20220825_234416489.jpg"},
	{Key: "PXL_20220624_202118144.jpg", URL: "/assets/legacy/PHOTO_UPLOAD/PXL_20220624_202118144.jpg"},
	{Key: "P3-Pandas.jpg", URL: "/assets/legacy/PHOTO_UPLOAD/P3-Pandas.jpg"},
	{Key: "IMG_9562.jpg", URL: "/assets/legacy/PHOTO_UPLOAD/IMG_9562.jpg"},
	{Key: "IMG_1303.jpg", URL: "/assets/legacy/PHOTO_UPLOAD/IMG_1303.jpg"},
	{Key: "68751000_2349672125131031_2481176910109868032_n.jpg", URL: "/assets/legacy/PHOTO_UPLOAD/68751000_2349672125131031_2481176910109868032_n.jpg"},
	{Key: "5417.jpg", URL: "/assets/legacy/PHOTO_UPLOAD/5417.jpg"},
	{Key: "5391.jpg", URL: "/assets/legacy/PHOTO_UPLOAD/5391.jpg"},
	{Key: "39589167_10155757807257444_293661516916326400_n.jpg", URL: "/assets/legacy/PHOTO_UPLOAD/39589167_10155757807257444_293661516916326400_n.jpg"},
	{Key: "37908849_2424251964253443_2092351111326334976_o.jpg", URL: "/assets/legacy/PHOTO_UPLOAD/37908849_2424251964253443_2092351111326334976_o.jpg"},
	{Key: "30171867_1848856805176517_119194382765219243_o.jpg", URL: "/assets/legacy/PHOTO_UPLOAD/30171867_1848856805176517_119194382765219243_o.jpg"},
	{Key: "26232082_2081691661842810_7925185430325802201_o.jpg", URL: "/assets/legacy/PHOTO_UPLOAD/26232082_2081691661842810_7925185430325802201_o.jpg"},
	{Key: "26221239_2081691298509513_4810060267960403425_o.jpg", URL: "/assets/legacy/PHOTO_UPLOAD/26221239_2081691298509513_4810060267960403425_o.jpg"},
	{Key: "26220357_2081691338509509_7840668898254917072_o.jpg", URL: "/assets/legacy/PHOTO_UPLOAD/26220357_2081691338509509_7840668898254917072_o.jpg"},
	{Key: "23737771_2009690599042917_7529802773065102394_o.jpg", URL: "/assets/legacy/PHOTO_UPLOAD/23737771_2009690599042917_7529802773065102394_o.jpg"},
	{Key: "18422295_1662045903807390_6641260450957339558_o.jpg", URL: "/assets/legacy/PHOTO_UPLOAD/18422295_1662045903807390_6641260450957339558_o.jpg"},
	{Key: "17630171_1484893918228079_7004971879548793379_n.jpg", URL: "/assets/legacy/PHOTO_UPLOAD/17630171_1484893918228079_7004971879548793379_n.jpg"},
	{Key: "17103441_1572038746141440_9194381162180073325_n.jpg", URL: "/assets/legacy/PHOTO_UPLOAD/17103441_1572038746141440_9194381162180073325_n.jpg"},
	{Key: "10710904_946719365340051_3394242802233982773_n.jpg", URL: "/assets/legacy/PHOTO_UPLOAD/10710904_946719365340051_3394242802233982773_n.jpg"},
	{Key: "1000009369.jpg", URL: "/assets/legacy/PHOTO_UPLOAD/1000009369.jpg"},
	{Key: "1000009176.jpg", URL: "/assets/legacy/PHOTO_UPLOAD/1000009176.jpg"},
	{Key: "1000009175.jpg", URL: "/assets/legacy/PHOTO_UPLOAD/1000009175.jpg"},
	{Key: "1000008857.jpg", URL: "/assets/legacy/PHOTO_UPLOAD/1000008857.jpg"},
	{Key: "1000008641.jpg", URL: "/assets/legacy/PHOTO_UPLOAD/1000008641.jpg"},
	{Key: "1000008632.jpg", URL: "/assets/legacy/PHOTO_UPLOAD/1000008632.jpg"},
	{Key: "1000008103.jpg", URL: "/assets/legacy/PHOTO_UPLOAD/1000008103.jpg"},
	{Key: "1000006829.jpg", URL: "/assets/legacy/PHOTO_UPLOAD/1000006829.jpg"},
	{Key: "1000006608.jpg", URL: "/assets/legacy/PHOTO_UPLOAD/1000006608.jpg"},
	{Key: "1000005244.jpg", URL: "/assets/legacy/PHOTO_UPLOAD/1000005244.jpg"},
}

func legacyGalleryArtifacts() []model.Artifact {
	baseTime := time.Date(2025, 1, 1, 1, 0, 0, 0, time.UTC)
	out := make([]model.Artifact, 0, len(LegacyGalleryPhotos))
	for idx, photo := range LegacyGalleryPhotos {
		id := fmt.Sprintf("legacy-gal-%02d", idx+1)
		out = append(out, model.Artifact{
			ID:         id,
			AssetKey:   "asset://" + id,
			Kind:       "image",
			Title:      photo.Key,
			URL:        photo.URL,
			MimeType:   "image/jpeg",
			Visibility: "public",
			Gallery:    true,
			CreatedAt:  baseTime.Add(-time.Duration(idx) * time.Second).Format(time.RFC3339),
		})
	}
	return out
}

// EnsureLegacyGalleryImported imports the legacy gallery photos when the store has no gallery artifacts yet.
func EnsureLegacyGalleryImported(ctx context.Context, repo *Repository) (int, error) {
	existing, err := repo.ListArtifacts(ctx, "")
	if err != nil {
		return 0, err
	}
	for _, art := range existing {
		if art.Gallery {
			return 0, nil
		}
	}
	return RestoreLegacyGallery(ctx, repo)
}

// RestoreLegacyGallery idempotently restores any missing legacy gallery photos into the artifacts collection.
func RestoreLegacyGallery(ctx context.Context, repo *Repository) (int, error) {
	existing, err := repo.ListArtifacts(ctx, "")
	if err != nil {
		return 0, err
	}
	byID := make(map[string]bool, len(existing))
	byURL := make(map[string]bool, len(existing))
	for _, art := range existing {
		byID[art.ID] = true
		if art.URL != "" {
			byURL[art.URL] = true
		}
	}

	restored := 0
	for _, art := range legacyGalleryArtifacts() {
		if byID[art.ID] || (art.URL != "" && byURL[art.URL]) {
			continue
		}
		if _, err := repo.SaveArtifact(ctx, art); err != nil {
			return restored, err
		}
		restored++
	}
	return restored, nil
}
