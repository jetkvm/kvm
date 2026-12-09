import { redirect } from "react-router";

import DevicesRoute from "@routes/devices";
import DevicesAlreadyAdopted from "@routes/devices.already-adopted";
import DevicesIdDeregister from "@routes/devices.$id.deregister";
import DeviceIdRename from "@routes/devices.$id.rename";
import SetupRoute from "@routes/devices.$id.setup";
import LoginRoute from "@routes/login";
import SignupRoute from "@routes/signup";

const account = async () => (await window.labDevice)?.state.cloud;

const one = async ({ params }: { params: { id?: string } }) => {
  const cloud = await account();
  const device = cloud?.devices.find(candidate => candidate.id === params.id);
  if (!device) return redirect("/devices");
  return { device: { ...device, user: { googleId: cloud?.user.sub } }, user: cloud?.user };
};

export const login = { Component: LoginRoute };
export const signup = { Component: SignupRoute };
export const alreadyAdopted = { Component: DevicesAlreadyAdopted };
export const devices = {
  Component: DevicesRoute,
  loader: async () => {
    const cloud = await account();
    return { devices: [...(cloud?.devices ?? [])], user: cloud?.user };
  },
};
export const setup = { Component: SetupRoute, action: SetupRoute.action, loader: one };
export const rename = { Component: DeviceIdRename, action: DeviceIdRename.action };
export const deregister = {
  Component: DevicesIdDeregister,
  action: DevicesIdDeregister.action,
};
export const connect = { loader: () => redirect("/") };
