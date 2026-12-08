import { Injectable } from '@nestjs/common'
import { InjectRepository } from '@nestjs/typeorm'
import { DataSource, Repository } from 'typeorm'
import { Order, OrderItem } from './entities/order.entity'
import { User } from './entities/user.entity'
import { Shipment } from './entities/shipment.entity'

@Injectable()
export class OrdersService {
  constructor(
    @InjectRepository(Order) private readonly orders: Repository<Order>,
    private readonly users: Repository<User>,
    private readonly dataSource: DataSource,
  ) {}

  findForUser(userId: string) {
    return this.orders.find({ where: { userId } })
  }

  async place(userId: string) {
    const user = await this.users.findOneByOrFail({ id: userId })
    return this.orders.save({ userId: user.id })
  }

  cancel(id: number) {
    return this.dataSource.getRepository(Order).delete(id)
  }

  ship(orderId: number) {
    return this.dataSource.manager.insert(Shipment, { carrier: 'post' })
  }

  async items(orderId: number) {
    const repo = this.dataSource.getRepository(OrderItem)
    return repo.createQueryBuilder('i').where('i.orderId = :orderId', { orderId }).getMany()
  }

  countAll() {
    return Order.count()
  }
}
