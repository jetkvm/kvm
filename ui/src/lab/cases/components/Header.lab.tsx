import DashboardNavbar from "@components/Header";

import { Case } from "../../Case";

export default function HeaderLab() {
  return (
    <Case title="Cloud account" className="">
      <DashboardNavbar
        isLoggedIn
        userEmail="user@example.com"
        links={[{ title: "Cloud devices", to: "#components/Header" }]}
      />
    </Case>
  );
}
