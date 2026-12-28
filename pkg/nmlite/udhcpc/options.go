package udhcpc

func (u *DHCPClient) GetNtpServers() []string {
	lease := u.GetLease()
	if lease == nil {
		return nil
	}
	servers := make([]string, len(lease.NTPServers))
	for i, server := range lease.NTPServers {
		servers[i] = server.String()
	}
	return servers
}
