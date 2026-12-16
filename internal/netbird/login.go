package netbird

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/netbirdio/netbird/client/embed"
	mgm "github.com/netbirdio/netbird/shared/management/client"
	"golang.org/x/oauth2"
	"golang.zx2c4.com/wireguard/wgctrl/wgtypes"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const deregisterTimeout = 10 * time.Second

type BrowserLogin struct {
	config     oauth2.Config
	device     *oauth2.DeviceAuthResponse
	useIDToken bool
}

func Register(ctx context.Context, opts Options, setupKey string) error {
	previousKey, err := storedPrivateKey(opts.StateDir)
	if err != nil {
		return err
	}
	joining := opts
	joining.StateDir = filepath.Join(opts.StateDir, "joining")
	if err := os.RemoveAll(joining.StateDir); err != nil {
		return err
	}
	if err := register(ctx, joining, embed.Options{SetupKey: setupKey}); err != nil {
		return errors.Join(err, os.RemoveAll(joining.StateDir))
	}
	if err := os.Rename(configPath(joining.StateDir), configPath(opts.StateDir)); err != nil {
		return err
	}
	if previousKey != "" {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), deregisterTimeout)
		defer cancel()
		if err := deregister(ctx, opts.ManagementURL, previousKey); err != nil {
			opts.Logf("failed to remove the previous device from the server: %v", err)
		}
	}
	return os.RemoveAll(joining.StateDir)
}

func register(ctx context.Context, opts Options, credentials embed.Options) error {
	client, err := startClient(ctx, opts, credentials)
	if err != nil {
		return err
	}
	return stopClient(client)
}

func Logout(ctx context.Context, opts Options) error {
	key, err := storedPrivateKey(opts.StateDir)
	if err != nil || key == "" {
		return errors.Join(err, os.RemoveAll(opts.StateDir))
	}
	return errors.Join(deregister(ctx, opts.ManagementURL, key), os.RemoveAll(opts.StateDir))
}

func deregister(ctx context.Context, managementURL, privateKey string) error {
	key, err := wgtypes.ParseKey(privateKey)
	if err != nil {
		return err
	}
	server, err := dialServer(ctx, managementURL, key)
	if err != nil {
		return err
	}
	defer server.Close()
	return server.Logout()
}

func BeginBrowserLogin(ctx context.Context, managementURL string) (*BrowserLogin, error) {
	key, err := wgtypes.GeneratePrivateKey()
	if err != nil {
		return nil, err
	}
	server, err := dialServer(ctx, managementURL, key)
	if err != nil {
		return nil, err
	}
	defer server.Close()

	flow, err := server.GetDeviceAuthorizationFlow()
	if code := status.Code(err); code == codes.NotFound || code == codes.Unimplemented {
		return nil, errors.New("this server has no browser login, use a setup key")
	}
	if err != nil {
		return nil, err
	}
	provider := flow.GetProviderConfig()
	scopes := strings.Fields(provider.GetScope())
	if len(scopes) == 0 {
		scopes = []string{"openid"}
	}
	login := &BrowserLogin{
		useIDToken: provider.GetUseIDToken(),
		config: oauth2.Config{
			ClientID: provider.GetClientID(),
			Scopes:   scopes,
			Endpoint: oauth2.Endpoint{
				DeviceAuthURL: provider.GetDeviceAuthEndpoint(),
				TokenURL:      provider.GetTokenEndpoint(),
				AuthStyle:     oauth2.AuthStyleInParams,
			},
		},
	}
	login.device, err = login.config.DeviceAuth(ctx, oauth2.SetAuthURLParam("audience", provider.GetAudience()))
	if err != nil {
		return nil, fmt.Errorf("failed to get a login link: %w", err)
	}
	if !strings.HasPrefix(login.url(), "https://") && !strings.HasPrefix(login.url(), "http://") {
		return nil, errors.New("the server sent a login link that is not a web address")
	}
	return login, nil
}

func (l *BrowserLogin) url() string {
	if l.device.VerificationURIComplete != "" {
		return l.device.VerificationURIComplete
	}
	return l.device.VerificationURI
}

func (l *BrowserLogin) code() string {
	if l.device.VerificationURIComplete != "" {
		return ""
	}
	return l.device.UserCode
}

func (l *BrowserLogin) wait(ctx context.Context) (string, error) {
	token, err := l.config.DeviceAccessToken(ctx, l.device)
	var refusal *oauth2.RetrieveError
	if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &refusal) && refusal.ErrorCode == "expired_token") {
		return "", errors.New("the login link expired")
	}
	if err != nil {
		return "", err
	}
	if !l.useIDToken {
		return token.AccessToken, nil
	}
	idToken, ok := token.Extra("id_token").(string)
	if !ok {
		return "", errors.New("the login server returned no ID token")
	}
	return idToken, nil
}

func dialServer(ctx context.Context, managementURL string, key wgtypes.Key) (*mgm.GrpcClient, error) {
	address, secure, err := serverAddress(managementURL)
	if err != nil {
		return nil, err
	}
	server, err := mgm.NewClient(ctx, address, key, secure)
	if err != nil {
		return nil, fmt.Errorf("the server %s does not answer: %w", address, err)
	}
	return server, nil
}
