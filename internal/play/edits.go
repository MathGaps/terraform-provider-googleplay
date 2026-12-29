// Copyright (c) MathGaps
// SPDX-License-Identifier: MPL-2.0

package play

import (
	"context"
	"net/http"
	"strings"
	"sync"

	"google.golang.org/api/androidpublisher/v3"
)

// lockPackage takes the edit lock of one app and returns its unlock function.
func (c *Client) lockPackage(packageName string) func() {
	value, _ := c.editLocks.LoadOrStore(packageName, &sync.Mutex{})
	mutex, _ := value.(*sync.Mutex)
	mutex.Lock()

	return mutex.Unlock
}

type editMode int

const (
	readOnly editMode = iota
	commit
	commitUnlessInReview
)

// ReadEdit opens an edit of the app, runs fn with its id and deletes the edit.
// Use it for calls that only read.
func (c *Client) ReadEdit(ctx context.Context, packageName string, fn func(editID string) error) error {
	return c.withEdit(ctx, packageName, readOnly, fn)
}

// CommitEdit opens an edit of the app, runs fn with its id and commits the
// edit. When fn or the commit fails the edit is deleted instead.
func (c *Client) CommitEdit(ctx context.Context, packageName string, fn func(editID string) error) error {
	return c.withEdit(ctx, packageName, commit, fn)
}

// CommitEditUnlessInReview fails if committing would cancel a review.
// If Play requires manual submission, save the edit for review in Play Console.
func (c *Client) CommitEditUnlessInReview(ctx context.Context, packageName string, fn func(editID string) error) error {
	return c.withEdit(ctx, packageName, commitUnlessInReview, fn)
}

func (c *Client) withEdit(ctx context.Context, packageName string, mode editMode, fn func(editID string) error) error {
	defer c.lockPackage(packageName)()

	edit, err := c.Service.Edits.Insert(packageName, &androidpublisher.AppEdit{}).Context(ctx).Do()
	if err != nil {
		return err
	}

	// An edit left open lingers until it expires. The delete is best effort and
	// deliberately ignores the caller's cancellation, and its own failure: the
	// error worth reporting is the one that led here.
	discard := func() {
		_ = c.Service.Edits.Delete(packageName, edit.Id).Context(context.WithoutCancel(ctx)).Do()
	}

	if err := fn(edit.Id); err != nil {
		discard()

		return err
	}

	if mode == readOnly {
		discard()

		return nil
	}

	call := c.Service.Edits.Commit(packageName, edit.Id).Context(ctx)
	if mode == commitUnlessInReview {
		call.ChangesInReviewBehavior("ERROR_IF_IN_REVIEW")
	}
	_, err = call.Do()
	if mode == commitUnlessInReview && StatusCode(err) == http.StatusBadRequest && strings.Contains(ErrorDetail(err), "changesNotSentForReview") {
		// Reuse the call so that the same review guard applies to the retry.
		_, err = call.ChangesNotSentForReview(true).Do()
	}
	if err != nil {
		discard()

		return err
	}

	return nil
}
