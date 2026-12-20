//
// Copyright (C) 2026 IOTech Ltd
//
// SPDX-License-Identifier: Apache-2.0

package application

import (
	"context"
	"testing"

	"github.com/edgexfoundry/go-mod-core-contracts/v4/dtos"
	"github.com/edgexfoundry/go-mod-core-contracts/v4/errors"
	"github.com/edgexfoundry/go-mod-core-contracts/v4/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/edgexfoundry/edgex-go/internal/core/metadata/infrastructure/interfaces/mocks"
	"github.com/edgexfoundry/edgex-go/internal/pkg/correlation"
)

const testProvisionWatcherName = "testProvisionWatcher"

// newProvisionWatcherWriteDBClientMock returns a DB client mock on which no device or provision watcher
// is associated with the device profile, so the profile deletion is allowed once no write is in flight.
func newProvisionWatcherWriteDBClientMock() *mocks.DBClient {
	dbClientMock := newDeviceWriteDBClientMock("unassociated-device")
	dbClientMock.On("DevicesByProfileName", 0, 1, profile).Return([]models.Device{}, nil)
	return dbClientMock
}

// A provision watcher being written is not in the database yet, so the profile deletion has to wait for
// the write instead of passing its association check and leaving the watcher with a deleted profile.
func TestAddProvisionWatcherBlocksProfileDeletion(t *testing.T) {
	writing, release := make(chan struct{}), make(chan struct{})
	dbClientMock := newProvisionWatcherWriteDBClientMock()
	dbClientMock.On("DeviceProfileNameExists", profile).Return(true, nil)
	dbClientMock.On("AddProvisionWatcher", mock.Anything).
		Return(models.ProvisionWatcher{Id: "test-provision-watcher-id", Name: testProvisionWatcherName}, nil).Once().
		Run(func(mock.Arguments) {
			close(writing)
			<-release
		})
	dic := newDeviceWriteDIC(dbClientMock)

	assertProfileDeletionBlocked(t, dic, writing, func() { close(release) }, func() {
		ctx, _ := correlation.FromContextOrNew(context.Background())
		_, err := AddProvisionWatcher(models.ProvisionWatcher{
			Name: testProvisionWatcherName, ServiceName: testDeviceServiceName,
			DiscoveredDevice: models.DiscoveredDevice{ProfileName: profile},
		}, ctx, dic)
		require.NoError(t, err)
	})
}

// A patch may move the provision watcher to another device profile, so the profile deletion has to wait
// for the update as well, otherwise it cannot see the watcher which is about to reference the profile.
func TestPatchProvisionWatcherBlocksProfileDeletion(t *testing.T) {
	pw := models.ProvisionWatcher{
		Name: testProvisionWatcherName, ServiceName: testDeviceServiceName,
		DiscoveredDevice: models.DiscoveredDevice{ProfileName: "old-" + profile},
	}
	newProfile := profile

	writing, release := make(chan struct{}), make(chan struct{})
	dbClientMock := newProvisionWatcherWriteDBClientMock()
	dbClientMock.On("ProvisionWatcherByName", pw.Name).Return(pw, nil)
	dbClientMock.On("DeviceProfileNameExists", newProfile).Return(true, nil)
	dbClientMock.On("UpdateProvisionWatcher", mock.Anything).Return(nil).Once().
		Run(func(mock.Arguments) {
			close(writing)
			<-release
		})
	dic := newDeviceWriteDIC(dbClientMock)

	assertProfileDeletionBlocked(t, dic, writing, func() { close(release) }, func() {
		ctx, _ := correlation.FromContextOrNew(context.Background())
		require.NoError(t, PatchProvisionWatcher(ctx, dtos.UpdateProvisionWatcher{
			Name:             &pw.Name,
			DiscoveredDevice: dtos.UpdateDiscoveredDevice{ProfileName: &newProfile},
		}, dic))
	})
}

// Patching a provision watcher to a device profile that does not exist must be refused like adding one
// is, otherwise the watcher is stored with a profile none of its discovered devices can be created with.
func TestPatchProvisionWatcherChecksProfileExistence(t *testing.T) {
	pw := models.ProvisionWatcher{Name: testProvisionWatcherName, ServiceName: testDeviceServiceName}
	unknownProfile := "unknown-profile"

	dbClientMock := newDeviceWriteDBClientMock("unassociated-device")
	dbClientMock.On("ProvisionWatcherByName", pw.Name).Return(pw, nil).Maybe()
	dbClientMock.On("DeviceProfileNameExists", unknownProfile).Return(false, nil)
	dbClientMock.On("UpdateProvisionWatcher", mock.Anything).Return(nil).Maybe()
	dic := newDeviceWriteDIC(dbClientMock)

	ctx, _ := correlation.FromContextOrNew(context.Background())
	err := PatchProvisionWatcher(ctx, dtos.UpdateProvisionWatcher{
		Name:             &pw.Name,
		DiscoveredDevice: dtos.UpdateDiscoveredDevice{ProfileName: &unknownProfile},
	}, dic)

	require.Error(t, err)
	assert.Equal(t, errors.KindEntityDoesNotExist, errors.Kind(err))
	dbClientMock.AssertNotCalled(t, "UpdateProvisionWatcher", mock.Anything)
}
