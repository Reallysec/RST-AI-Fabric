// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

// Video is a video generation job and the upstream that has it.
type Video struct {
	ID              string
	ProjectID       string
	ModelID         string
	UpstreamID      string
	UpstreamVideoID string
}

// CreateVideo also forgets jobs older than 30 days; engines keep the files for
// hours or days at most.
func (s *Store) CreateVideo(ctx context.Context, v *Video) error {
	if _, err := s.DB.Exec(ctx, `DELETE FROM videos WHERE created_at < now() - interval '30 days'`); err != nil {
		return err
	}
	_, err := s.DB.Exec(ctx, `INSERT INTO videos (id, project_id, model_id, upstream_id, upstream_video_id) VALUES ($1, $2, $3, $4, $5)`,
		v.ID, v.ProjectID, v.ModelID, v.UpstreamID, v.UpstreamVideoID)
	return err
}

// GetVideo returns a job of the project, ErrNotFound for any other id.
func (s *Store) GetVideo(ctx context.Context, projectID, id string) (*Video, error) {
	var v Video
	err := s.DB.QueryRow(ctx, `SELECT id, project_id, model_id, upstream_id, upstream_video_id FROM videos WHERE id=$1 AND project_id=$2`, id, projectID).
		Scan(&v.ID, &v.ProjectID, &v.ModelID, &v.UpstreamID, &v.UpstreamVideoID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &v, err
}

func (s *Store) DeleteVideo(ctx context.Context, id string) error {
	_, err := s.DB.Exec(ctx, `DELETE FROM videos WHERE id=$1`, id)
	return err
}
